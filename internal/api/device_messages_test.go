package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"els-feedback-proxy/internal/config"
	"els-feedback-proxy/internal/github"
	"els-feedback-proxy/internal/security"
	"els-feedback-proxy/internal/store"
)

type deviceMessageTestGitHub struct {
	statusQueryTestGitHub
	created []github.CreateIssueInput
}

func (g *deviceMessageTestGitHub) CreateIssue(_ context.Context, input github.CreateIssueInput) (github.CreateIssueResult, error) {
	g.created = append(g.created, input)
	return github.CreateIssueResult{Number: len(g.created), URL: "https://example.test/issue"}, nil
}

func TestFeedbackDeviceIdentifierRequiresProofAndPreservesLegacyClients(t *testing.T) {
	dataDir := t.TempDir()
	tickets, err := store.NewTicketStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	gh := &deviceMessageTestGitHub{}
	challenge := security.NewChallengeManager(time.Minute, time.Minute, 5, time.Minute)
	s := NewServer(config.Config{DataDir: dataDir, IssuesPath: "/v1/feedback/issues", RequiredUAKeyword: "ETOS"}, gh, &announcementTestLimiter{}, &statusQueryTestDedupe{}, challenge, tickets, nil, nil, nil, nil, nil, nil)
	const token = "1212121212121212121212121212121212121212121212121212121212121212"
	id, _ := store.DeviceIDForToken(token)
	for _, test := range []struct {
		id, credential string
		status         int
	}{
		{"", "", 200}, {id, "", 401}, {id, id, 401}, {id, token, 200},
	} {
		payload, err := json.Marshal(SubmitIssueRequest{DeviceID: test.id, Type: "suggestion", Title: "反馈设备测试", Detail: "这是用于验证设备身份的合成反馈正文。"})
		if err != nil {
			t.Fatal(err)
		}
		bundle := challenge.Issue("192.0.2.1", 0)
		timestamp := fmt.Sprint(time.Now().Unix())
		r := httptest.NewRequest("POST", "/v1/feedback/issues", strings.NewReader(string(payload)))
		r.RemoteAddr = "192.0.2.1:12345"
		r.Header.Set("User-Agent", "ETOS")
		r.Header.Set("X-ELS-Challenge-Id", bundle.ChallengeID)
		r.Header.Set("X-ELS-Timestamp", timestamp)
		r.Header.Set("X-ELS-Signature", signSurveyTestRequest(bundle, timestamp, "/v1/feedback/issues", payload))
		if test.credential != "" {
			r.Header.Set("Authorization", "Bearer "+test.credential)
		}
		w := httptest.NewRecorder()
		s.engine.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("反馈身份验证期望 %d，实际 %d：%s", test.status, w.Code, w.Body.String())
		}
	}
	if len(gh.created) != 2 || !strings.Contains(gh.created[1].Body, id) || strings.Contains(gh.created[1].Body, token) {
		t.Fatal("GitHub 只能收到公开标识，不能收到秘密凭据")
	}
	if strings.Contains(gh.created[0].Body, "设备标识") {
		t.Fatal("旧客户端没有标识时不能伪造标识")
	}
}

func TestDeviceMessagePrivateLifecycle(t *testing.T) {
	const adminToken = "device-message-admin-token"
	const token = "1212121212121212121212121212121212121212121212121212121212121212"
	id, _ := store.DeviceIDForToken(token)
	s := NewServer(config.Config{DataDir: t.TempDir(), AdminListenAddr: "127.0.0.1:8521", AnnouncementAdminToken: adminToken}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	input := `{"device_id":"` + id + `","title":"补充联系方式","note":"仅管理员可见","questions":[{"id":"q","question":"如何联系？","type":"single_select","options":[],"allow_other":true,"required":true}]}`
	created := performAdminRequest(s, http.MethodPost, "/v1/admin/device-messages", input, adminToken)
	if created.Code != 201 {
		t.Fatalf("创建失败: %s", created.Body.String())
	}
	var envelope struct {
		Record store.DeviceMessage `json:"record"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, credential, deviceID string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("X-ELS-Device-ID", deviceID)
		w := httptest.NewRecorder()
		s.engine.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/admin/device-messages", "/v1/admin/device-messages"} {
		if result := request("GET", path, "", token, id); result.Code != 404 {
			t.Fatal("管理接口不能暴露到公网")
		}
	}
	unauthorized := request("GET", "/v1/device-messages", "", id, id)
	if unauthorized.Code != 401 || unauthorized.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("公开设备标识不能用作凭据，错误响应也不能缓存")
	}
	pending := request("GET", "/v1/device-messages", "", token, id)
	if pending.Code != 200 || !strings.Contains(pending.Body.String(), envelope.Record.Key) || strings.Contains(pending.Body.String(), "仅管理员可见") || strings.Contains(pending.Body.String(), token) {
		t.Fatal("客户端响应不应泄漏内部备注或凭据")
	}
	other := strings.Repeat("34", 32)
	otherID, _ := store.DeviceIDForToken(other)
	if result := request("GET", "/v1/device-messages", "", other, otherID); result.Body.String() != "[]" {
		t.Fatal("其他设备不能读取留言")
	}
	path := "/v1/device-messages/" + envelope.Record.Key + "/responses"
	answer := `{"answers":[{"question_id":"q","other_text":"private@example.test"}],"dismissed":false}`
	if result := request("POST", path, answer, other, otherID); result.Code != 404 {
		t.Fatal("其他设备不能回答留言")
	}
	for i := 0; i < 2; i++ {
		if result := request("POST", path, answer, token, id); result.Code != 200 {
			t.Fatalf("原答卷重试应成功: %s", result.Body.String())
		}
	}
	if result := request("GET", "/v1/device-messages", "", token, id); result.Body.String() != "[]" {
		t.Fatal("回答后不能继续打扰用户")
	}
	results := performAdminRequest(s, "GET", "/v1/admin/device-messages", "", adminToken)
	if !strings.Contains(results.Body.String(), "private@example.test") || !strings.Contains(results.Body.String(), `"status":"answered"`) {
		t.Fatal("后台应能读取回答及完成状态")
	}
	if result := performAdminRequest(s, "GET", "/v1/admin/device-messages", "", "wrong"); result.Code != 401 {
		t.Fatal("私密回答必须经过管理鉴权")
	}
}
