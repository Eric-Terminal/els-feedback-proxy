package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

const (
	adminSessionCookieName           = "els_admin_session"
	legacyAnnouncementAdminCookie    = "els_announcement_admin"
	adminSessionTTL                  = 12 * time.Hour
	adminSessionTokenBytes           = 32
	defaultMaxConcurrentAdminSession = 32
)

type adminSession struct {
	username  string
	expiresAt time.Time
}

// adminSessionStore 在服务端内存中维护可主动吊销的管理台会话，
// 避免无状态签名 Cookie 在退出或凭据泄露后仍能继续访问后台。
type adminSessionStore struct {
	mu          sync.Mutex
	sessions    map[string]adminSession
	ttl         time.Duration
	maxSessions int
	now         func() time.Time
}

func newAdminSessionStore(ttl time.Duration, maxSessions int) *adminSessionStore {
	if ttl <= 0 {
		ttl = adminSessionTTL
	}
	if maxSessions <= 0 {
		maxSessions = defaultMaxConcurrentAdminSession
	}
	return &adminSessionStore{
		sessions:    make(map[string]adminSession),
		ttl:         ttl,
		maxSessions: maxSessions,
		now:         time.Now,
	}
}

func (s *adminSessionStore) issue(username string) (string, time.Time, error) {
	raw := make([]byte, adminSessionTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("生成管理会话随机令牌失败: %w", err)
	}
	token := hex.EncodeToString(raw)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	s.purgeExpiredLocked(now)
	for len(s.sessions) >= s.maxSessions {
		s.evictSoonestLocked()
	}

	expiresAt := now.Add(s.ttl)
	s.sessions[token] = adminSession{
		username:  username,
		expiresAt: expiresAt,
	}
	return token, expiresAt, nil
}

func (s *adminSessionStore) authenticate(token string) (string, bool) {
	if s == nil || len(token) != adminSessionTokenBytes*2 {
		return "", false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[token]
	if !ok {
		return "", false
	}
	if !s.now().UTC().Before(session.expiresAt) {
		delete(s.sessions, token)
		return "", false
	}
	return session.username, true
}

func (s *adminSessionStore) revoke(token string) {
	if s == nil || token == "" {
		return
	}
	s.mu.Lock()
	delete(s.sessions, token)
	s.mu.Unlock()
}

func (s *adminSessionStore) purgeExpiredLocked(now time.Time) {
	for token, session := range s.sessions {
		if !now.Before(session.expiresAt) {
			delete(s.sessions, token)
		}
	}
}

func (s *adminSessionStore) evictSoonestLocked() {
	var oldestToken string
	var oldestExpiry time.Time
	for token, session := range s.sessions {
		if oldestToken == "" || session.expiresAt.Before(oldestExpiry) {
			oldestToken = token
			oldestExpiry = session.expiresAt
		}
	}
	if oldestToken != "" {
		delete(s.sessions, oldestToken)
	}
}

// constantTimeStringEqual 先对输入取定长 SHA-256 再做常量时间比对，
// 防止 subtle.ConstantTimeCompare 因长度不同提前返回而泄露口令或用户名长度。
func constantTimeStringEqual(provided, expected string) bool {
	providedHash := sha256.Sum256([]byte(provided))
	expectedHash := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(providedHash[:], expectedHash[:]) == 1
}
