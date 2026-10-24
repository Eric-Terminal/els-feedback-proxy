package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

var (
	ErrDeviceMessageNotFound = errors.New("留言不存在")
	ErrDeviceMessageClosed   = errors.New("留言已关闭")
)

// 标识可公开用于定位设备；只有持有随机凭据的客户端才能读取或回答留言。
func DeviceIDForToken(token string) (string, bool) {
	secret, err := hex.DecodeString(token)
	if err != nil || len(secret) != 32 || token != strings.ToLower(token) {
		return "", false
	}
	sum := sha256.Sum256(secret)
	return hex.EncodeToString(sum[:]), true
}

func ValidDeviceID(id string) bool {
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 32 && id == strings.ToLower(id)
}

type DeviceMessageInput struct {
	DeviceID    string           `json:"device_id"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Note        string           `json:"note,omitempty"`
	IssueNumber int              `json:"issue_number,omitempty"`
	Questions   []SurveyQuestion `json:"questions"`
}

type DeviceMessageResponse struct {
	Answers   []SurveyAnswer `json:"answers"`
	Dismissed bool           `json:"dismissed"`
}

type DeviceMessage struct {
	DeviceMessageInput
	Key       string                 `json:"key"`
	Status    string                 `json:"status"`
	CreatedAt time.Time              `json:"created_at"`
	ClosedAt  *time.Time             `json:"closed_at,omitempty"`
	Response  *DeviceMessageResponse `json:"response,omitempty"`
}

// 客户端只接收问题，不下发后台备注、设备标识及历史回答。
type PendingDeviceMessage struct {
	Key         string           `json:"key"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Questions   []SurveyQuestion `json:"questions"`
}

type deviceMessageFile struct {
	Version int             `json:"version"`
	Records []DeviceMessage `json:"records"`
}

type DeviceMessageStore struct {
	mu      sync.RWMutex
	file    string
	records []DeviceMessage
}

func NewDeviceMessageStore(dataDir string) (*DeviceMessageStore, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	s := &DeviceMessageStore{file: filepath.Join(dataDir, "device-messages.json"), records: []DeviceMessage{}}
	data, err := os.ReadFile(s.file)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var payload deviceMessageFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	if payload.Version != 1 {
		return nil, fmt.Errorf("不支持的设备留言文件版本")
	}
	s.records = payload.Records
	return s, nil
}

func (s *DeviceMessageStore) List(deviceID string) []DeviceMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := []DeviceMessage{}
	for i := len(s.records) - 1; i >= 0; i-- {
		if deviceID == "" || s.records[i].DeviceID == deviceID {
			result = append(result, cloneDeviceMessage(s.records[i]))
		}
	}
	return result
}

func (s *DeviceMessageStore) Pending(deviceID string) []PendingDeviceMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := []PendingDeviceMessage{}
	for _, record := range s.records {
		if record.DeviceID == deviceID && record.Status == "pending" {
			result = append(result, PendingDeviceMessage{record.Key, record.Title, record.Description, cloneSurveyQuestions(record.Questions)})
		}
	}
	return result
}

func (s *DeviceMessageStore) Create(input DeviceMessageInput) (DeviceMessage, error) {
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	input.Note = strings.TrimSpace(input.Note)
	if !ValidDeviceID(input.DeviceID) {
		return DeviceMessage{}, fmt.Errorf("设备标识必须为 64 位小写十六进制字符串")
	}
	if input.IssueNumber < 0 || len([]rune(input.Note)) > 2000 {
		return DeviceMessage{}, fmt.Errorf("关联工单或内部备注无效")
	}
	key, err := newSurveyKey()
	if err != nil {
		return DeviceMessage{}, err
	}
	definition := SurveyRecord{Key: key, ID: 1, Title: input.Title, Description: input.Description, Questions: cloneSurveyQuestions(input.Questions)}
	normalizeSurveyRecord(&definition)
	// 无题目表示只需确认收到；纯文字题使用空选项和 allow_other。
	if err := validateDeviceMessageDefinition(definition); err != nil {
		return DeviceMessage{}, err
	}
	input.Title, input.Description, input.Questions = definition.Title, definition.Description, definition.Questions
	record := DeviceMessage{DeviceMessageInput: input, Key: key, Status: "pending", CreatedAt: time.Now().UTC()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) >= 10000 {
		return DeviceMessage{}, fmt.Errorf("留言存储已达到上限，请删除已处理的留言")
	}
	pending := 0
	for _, existing := range s.records {
		if existing.DeviceID == input.DeviceID && existing.Status == "pending" {
			pending++
		}
	}
	if pending >= 10 {
		return DeviceMessage{}, fmt.Errorf("该设备待处理留言不能超过 10 条")
	}
	s.records = append(s.records, record)
	if err := s.saveLocked(); err != nil {
		s.records = s.records[:len(s.records)-1]
		return DeviceMessage{}, err
	}
	return cloneDeviceMessage(record), nil
}

func validateDeviceMessageDefinition(record SurveyRecord) error {
	if n := len([]rune(record.Title)); n < 1 || n > 200 {
		return fmt.Errorf("标题长度必须在 1 到 200 个字符之间")
	}
	if len([]rune(record.Description)) > 2000 {
		return fmt.Errorf("说明不能超过 2000 个字符")
	}
	if len(record.Questions) > maxSurveyQuestions {
		return fmt.Errorf("题目不能超过 %d 道", maxSurveyQuestions)
	}
	return validateSurveyQuestions(record.Questions, true)
}

func (s *DeviceMessageStore) Respond(deviceID, key string, input DeviceMessageResponse) error {
	normalized := SurveyResponseInput{Answers: cloneSurveyAnswers(input.Answers)}
	normalizeSurveyResponseInput(&normalized)
	input.Answers = normalized.Answers
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, record := range s.records {
		if record.Key != key || record.DeviceID != deviceID {
			continue
		}
		if record.Status != "pending" {
			// 保存成功但响应丢失时，原答卷的重试仍视为成功，不能覆盖已经完成的回答。
			if record.Response != nil && reflect.DeepEqual(*record.Response, input) {
				return nil
			}
			return ErrDeviceMessageClosed
		}
		if input.Dismissed {
			if len(input.Answers) != 0 {
				return fmt.Errorf("拒绝回答时不能同时提交答卷")
			}
		} else if err := validateSurveyResponse(SurveyRecord{Questions: record.Questions}, normalized); err != nil {
			return err
		}
		now := time.Now().UTC()
		updated := record
		updated.Status, updated.ClosedAt, updated.Response = "answered", &now, &input
		if input.Dismissed {
			updated.Status = "dismissed"
		}
		s.records[i] = updated
		if err := s.saveLocked(); err != nil {
			s.records[i] = record
			return err
		}
		return nil
	}
	return ErrDeviceMessageNotFound
}

func (s *DeviceMessageStore) Close(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, record := range s.records {
		if record.Key != key {
			continue
		}
		if record.Status != "pending" {
			return nil
		}
		now := time.Now().UTC()
		s.records[i].Status, s.records[i].ClosedAt = "closed", &now
		if err := s.saveLocked(); err != nil {
			s.records[i] = record
			return err
		}
		return nil
	}
	return ErrDeviceMessageNotFound
}

func (s *DeviceMessageStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, record := range s.records {
		if record.Key != key {
			continue
		}
		previous := append([]DeviceMessage(nil), s.records...)
		s.records = append(s.records[:i], s.records[i+1:]...)
		if err := s.saveLocked(); err != nil {
			s.records = previous
			return err
		}
		return nil
	}
	return ErrDeviceMessageNotFound
}

func (s *DeviceMessageStore) saveLocked() error {
	return writeSurveyJSONAtomically(s.file, ".device-messages-*.tmp", deviceMessageFile{1, s.records}, "设备留言")
}

func cloneDeviceMessage(record DeviceMessage) DeviceMessage {
	record.Questions = cloneSurveyQuestions(record.Questions)
	if record.ClosedAt != nil {
		value := *record.ClosedAt
		record.ClosedAt = &value
	}
	if record.Response != nil {
		response := *record.Response
		response.Answers = cloneSurveyAnswers(response.Answers)
		record.Response = &response
	}
	return record
}
