package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func deviceMessageFixture(t *testing.T) (*DeviceMessageStore, DeviceMessage, string) {
	t.Helper()
	s, err := NewDeviceMessageStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := DeviceIDForToken(strings.Repeat("12", 32))
	record, err := s.Create(DeviceMessageInput{DeviceID: id, Title: "请补充反馈", Note: "内部备注", Questions: []SurveyQuestion{{ID: "contact", Question: "方便怎样联系？", Type: "single_select", AllowOther: true, Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	return s, record, id
}

func TestDeviceMessageIdentityAndIsolation(t *testing.T) {
	s, record, id := deviceMessageFixture(t)
	otherID, _ := DeviceIDForToken(strings.Repeat("34", 32))
	if len(s.Pending(otherID)) != 0 || len(s.Pending(id)) != 1 {
		t.Fatal("留言必须按设备隔离")
	}
	if err := s.Respond(otherID, record.Key, DeviceMessageResponse{Dismissed: true}); !errors.Is(err, ErrDeviceMessageNotFound) {
		t.Fatal("其他设备不能关闭留言")
	}
	for _, token := range []string{"", "xyz", strings.Repeat("AA", 32), strings.Repeat("00", 31)} {
		if _, valid := DeviceIDForToken(token); valid {
			t.Fatalf("不应接受凭据格式 %q", token)
		}
	}
	derived, valid := DeviceIDForToken(strings.Repeat("00", 32))
	if !valid || derived != "66687aadf862bd776c8fc18b8e9f8e20089714856ee233b3902a591d0d5f2925" {
		t.Fatal("与 Swift 共享的 SHA-256 标识向量不一致")
	}
}

func TestDeviceMessageAnswersCloseAtomicallyAndRetry(t *testing.T) {
	s, record, id := deviceMessageFixture(t)
	if err := s.Respond(id, record.Key, DeviceMessageResponse{}); err == nil {
		t.Fatal("必答题不能留空")
	}
	response := DeviceMessageResponse{Answers: []SurveyAnswer{{QuestionID: "contact", OtherText: "私密联系方式"}}}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Respond(id, record.Key, response); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(s.Pending(id)) != 0 {
		t.Fatal("回答成功后应停止下发")
	}
	loaded, err := NewDeviceMessageStore(filepath.Dir(s.file))
	if err != nil {
		t.Fatal(err)
	}
	result := loaded.List(id)[0]
	if result.Status != "answered" || result.ClosedAt == nil || result.Response.Answers[0].OtherText != "私密联系方式" {
		t.Fatal("回答和关闭状态应同时持久化")
	}
	changed := DeviceMessageResponse{Answers: []SurveyAnswer{{QuestionID: "contact", OtherText: "覆盖答案"}}}
	if !errors.Is(loaded.Respond(id, record.Key, changed), ErrDeviceMessageClosed) {
		t.Fatal("关闭后不能改写答卷")
	}
	info, err := os.Stat(s.file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("私密留言文件应仅当前用户可读写")
	}
	result.Response.Answers[0].OtherText = "修改返回副本"
	if loaded.List(id)[0].Response.Answers[0].OtherText != "私密联系方式" {
		t.Fatal("读取结果不能修改存储中的回答")
	}
}

func TestDeviceMessageCloseDismissDeleteAndWriteFailure(t *testing.T) {
	s, record, id := deviceMessageFixture(t)
	if err := s.Respond(id, record.Key, DeviceMessageResponse{Dismissed: true}); err != nil {
		t.Fatal(err)
	}
	if s.List(id)[0].Status != "dismissed" {
		t.Fatal("拒绝回答应关闭留言")
	}
	if err := s.Delete(record.Key); err != nil || len(s.List(id)) != 0 {
		t.Fatal("删除应同时删除私密回答")
	}
	record, err := s.Create(DeviceMessageInput{DeviceID: id, Title: "无需回答的通知"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(record.Key); err != nil {
		t.Fatal(err)
	}
	if err := s.Respond(id, record.Key, DeviceMessageResponse{}); !errors.Is(err, ErrDeviceMessageClosed) {
		t.Fatal("后台关闭后不能提交")
	}
	record, err = s.Create(DeviceMessageInput{DeviceID: id, Title: "确认通知"})
	if err != nil {
		t.Fatal(err)
	}
	original := s.file
	s.file = filepath.Join(t.TempDir(), "missing", "messages.json")
	if err := s.Respond(id, record.Key, DeviceMessageResponse{}); err == nil {
		t.Fatal("落盘失败不能返回成功")
	}
	if len(s.Pending(id)) != 1 {
		t.Fatal("落盘失败应恢复待回答状态")
	}
	s.file = original
	if err := s.Respond(id, record.Key, DeviceMessageResponse{}); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceMessageQuestionAndAnswerValidation(t *testing.T) {
	s, _, id := deviceMessageFixture(t)
	input := DeviceMessageInput{DeviceID: id, Title: "选择问题", Questions: []SurveyQuestion{{ID: "q", Question: "请选择", Type: "single_select", Required: true, Options: []SurveyOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}}}}
	record, err := s.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, answers := range [][]SurveyAnswer{
		{{QuestionID: "unknown", OtherText: "值"}},
		{{QuestionID: "q", SelectedOptionIDs: []string{"unknown"}}},
		{{QuestionID: "q", SelectedOptionIDs: []string{"a", "b"}}},
		{{QuestionID: "q", OtherText: "不允许的自由文字"}},
		{{QuestionID: "q", SelectedOptionIDs: []string{"a"}}, {QuestionID: "q", SelectedOptionIDs: []string{"b"}}},
	} {
		if err := s.Respond(id, record.Key, DeviceMessageResponse{Answers: answers}); err == nil {
			t.Fatal("无效答卷不应被接收")
		}
	}
	input.Questions[0].Options = nil
	if _, err := s.Create(input); err == nil {
		t.Fatal("无选项题必须允许文字输入")
	}
	input.Questions[0].AllowOther = true
	input.Questions = append(input.Questions, input.Questions[0])
	if _, err := s.Create(input); err == nil {
		t.Fatal("不能创建重复题号")
	}
}
