package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"els-feedback-proxy/internal/config"
	"els-feedback-proxy/internal/store"
)

type announcementTestLimiter struct{}

func (l *announcementTestLimiter) Allow(key string, limit int, window time.Duration) bool {
	return true
}

func TestPublicAnnouncementsReturnsEmptyArrayAndSupportsETag(t *testing.T) {
	server := newAnnouncementTestServer(t, "")

	request := httptest.NewRequest(http.MethodGet, "/v1/announcements", nil)
	response := httptest.NewRecorder()
	server.engine.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("期望返回 200，实际 %d body=%s", response.Code, response.Body.String())
	}
	if response.Body.String() != "[]" {
		t.Fatalf("空公告应返回 JSON 数组，实际 %s", response.Body.String())
	}
	if response.Header().Get("Cloudflare-CDN-Cache-Control") == "" {
		t.Fatalf("公告接口应设置 Cloudflare CDN 缓存策略")
	}

	etag := response.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("公告接口应返回 ETag")
	}
	conditionalRequest := httptest.NewRequest(http.MethodGet, "/v1/announcements", nil)
	conditionalRequest.Header.Set("If-None-Match", etag)
	conditionalResponse := httptest.NewRecorder()
	server.engine.ServeHTTP(conditionalResponse, conditionalRequest)
	if conditionalResponse.Code != http.StatusNotModified {
		t.Fatalf("ETag 命中时应返回 304，实际 %d", conditionalResponse.Code)
	}
}

func TestAnnouncementAdminCRUDPublishesOnlyEnabledRecords(t *testing.T) {
	const adminToken = "test-admin-token"
	server := newAnnouncementTestServer(t, adminToken)

	draft := `{
		"id": 2026072301,
		"type": "info",
		"language": "zh-Hans",
		"title": "草稿公告",
		"body": "这条公告暂时不发布。",
		"enabled": false
	}`
	createResponse := performAdminRequest(
		server,
		http.MethodPost,
		"/v1/admin/announcements",
		draft,
		adminToken,
	)
	if createResponse.Code != http.StatusCreated {
		t.Fatalf("创建草稿期望 201，实际 %d body=%s", createResponse.Code, createResponse.Body.String())
	}

	var createdPayload struct {
		Record store.AnnouncementRecord `json:"record"`
	}
	if err := json.Unmarshal(createResponse.Body.Bytes(), &createdPayload); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	if createdPayload.Record.Key == "" {
		t.Fatalf("创建响应缺少公告 key")
	}

	publicDraftResponse := httptest.NewRecorder()
	server.engine.ServeHTTP(
		publicDraftResponse,
		httptest.NewRequest(http.MethodGet, "/v1/announcements", nil),
	)
	if publicDraftResponse.Body.String() != "[]" {
		t.Fatalf("草稿不应出现在公开接口，实际 %s", publicDraftResponse.Body.String())
	}

	published := `{
		"id": 2026072301,
		"type": "warning",
		"language": "zh-Hans",
		"platform": "iOS",
		"title": "已发布公告",
		"body": "这条公告应当出现在客户端接口。",
		"enabled": true
	}`
	updateResponse := performAdminRequest(
		server,
		http.MethodPut,
		"/v1/admin/announcements/"+createdPayload.Record.Key,
		published,
		adminToken,
	)
	if updateResponse.Code != http.StatusOK {
		t.Fatalf("发布公告期望 200，实际 %d body=%s", updateResponse.Code, updateResponse.Body.String())
	}

	publicResponse := httptest.NewRecorder()
	server.engine.ServeHTTP(
		publicResponse,
		httptest.NewRequest(http.MethodGet, "/v1/announcements", nil),
	)
	if !strings.Contains(publicResponse.Body.String(), `"title":"已发布公告"`) ||
		strings.Contains(publicResponse.Body.String(), `"key"`) ||
		strings.Contains(publicResponse.Body.String(), `"enabled"`) {
		t.Fatalf("公开公告字段不正确: %s", publicResponse.Body.String())
	}

	deleteResponse := performAdminRequest(
		server,
		http.MethodDelete,
		"/v1/admin/announcements/"+createdPayload.Record.Key,
		"",
		adminToken,
	)
	if deleteResponse.Code != http.StatusNoContent {
		t.Fatalf("删除公告期望 204，实际 %d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
}

func TestAnnouncementAdminLoginCreatesProtectedSession(t *testing.T) {
	const adminToken = "cli-only-admin-token"
	server := newAnnouncementTestServer(t, adminToken)

	form := url.Values{
		"username": {"eric"},
		"password": {"web-admin-password-123"},
	}
	loginRequest := httptest.NewRequest(
		http.MethodPost,
		"/admin/login",
		strings.NewReader(form.Encode()),
	)
	loginRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginResponse := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(loginResponse, loginRequest)

	if loginResponse.Code != http.StatusSeeOther {
		t.Fatalf("登录成功应返回 303，实际 %d", loginResponse.Code)
	}
	sessionCookie := findCookieByName(loginResponse.Result().Cookies(), adminSessionCookieName)
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.Secure {
		t.Fatalf("管理会话 Cookie 安全属性不正确: %+v", loginResponse.Result().Cookies())
	}

	pageRequest := httptest.NewRequest(http.MethodGet, "/admin/announcements", nil)
	pageRequest.AddCookie(sessionCookie)
	pageResponse := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(pageResponse, pageRequest)
	if pageResponse.Code != http.StatusOK ||
		!strings.Contains(pageResponse.Body.String(), "内容与语言版本") {
		t.Fatalf("登录后未返回管理页面: code=%d body=%s", pageResponse.Code, pageResponse.Body.String())
	}

	crossOriginRequest := httptest.NewRequest(
		http.MethodPost,
		"/v1/admin/announcements",
		strings.NewReader(`{"id":1,"type":"info","title":"标题","body":"正文","enabled":true}`),
	)
	crossOriginRequest.Host = "feedback.els.ericterminal.com"
	crossOriginRequest.Header.Set("Origin", "https://attacker.example")
	crossOriginRequest.Header.Set("Content-Type", "application/json")
	crossOriginRequest.AddCookie(sessionCookie)
	crossOriginResponse := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(crossOriginResponse, crossOriginRequest)
	if crossOriginResponse.Code != http.StatusForbidden {
		t.Fatalf("跨站管理请求应被拒绝，实际 %d", crossOriginResponse.Code)
	}
}

func TestPublicListenerDoesNotRegisterAdminRoutes(t *testing.T) {
	server := newAnnouncementTestServer(t, "browser-admin-token")

	for _, path := range []string{
		"/",
		"/admin",
		"/admin/announcements",
		"/admin/surveys",
		"/v1/admin/announcements",
		"/v1/admin/surveys",
	} {
		response := httptest.NewRecorder()
		server.engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("公网监听器不应注册 %s，实际返回 %d", path, response.Code)
		}
	}

	adminResponse := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(
		adminResponse,
		httptest.NewRequest(http.MethodGet, "/", nil),
	)
	if adminResponse.Code != http.StatusUnauthorized ||
		!strings.Contains(adminResponse.Body.String(), "用户名") ||
		!strings.Contains(adminResponse.Body.String(), "密码") {
		t.Fatalf("内网管理监听器未登录应返回 401 登录页，实际返回 %d", adminResponse.Code)
	}
}

func TestAdminHomeRequiresAuthenticatedSession(t *testing.T) {
	server := newAnnouncementTestServer(t, "cli-admin-token-1234")

	unauthenticated := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(
		unauthenticated,
		httptest.NewRequest(http.MethodGet, "/", nil),
	)
	if unauthenticated.Code != http.StatusUnauthorized ||
		len(unauthenticated.Result().Cookies()) != 0 {
		t.Fatalf("未登录访问管理首页不得自动签发会话: code=%d cookies=%+v", unauthenticated.Code, unauthenticated.Result().Cookies())
	}

	sessionCookie := loginTestAdminWeb(t, server, "eric", "web-admin-password-123", "/")
	homeRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	homeRequest.AddCookie(sessionCookie)
	homeResponse := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(homeResponse, homeRequest)
	if homeResponse.Code != http.StatusOK ||
		!strings.Contains(homeResponse.Body.String(), "<h2>概览</h2>") ||
		!strings.Contains(homeResponse.Body.String(), "管理项目") ||
		!strings.Contains(homeResponse.Body.String(), `href="/admin/announcements"`) ||
		!strings.Contains(homeResponse.Body.String(), `href="/admin/surveys"`) ||
		!strings.Contains(homeResponse.Body.String(), `href="/admin/device-messages"`) ||
		!strings.Contains(homeResponse.Body.String(), `href="/admin/distribution"`) ||
		!strings.Contains(homeResponse.Body.String(), "<code>eric</code>") {
		t.Fatalf("认证后管理首页响应不正确: code=%d body=%s", homeResponse.Code, homeResponse.Body.String())
	}
	if contentType := homeResponse.Header().Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Fatalf("管理首页 Content-Type 不正确: %s", contentType)
	}
}

func newAnnouncementTestServer(t *testing.T, adminToken string) *Server {
	t.Helper()
	announcementStore, err := store.NewAnnouncementStore(t.TempDir())
	if err != nil {
		t.Fatalf("初始化公告存储失败: %v", err)
	}
	webUser := ""
	webPass := ""
	if adminToken != "" {
		webUser = "eric"
		webPass = "web-admin-password-123"
	}
	return NewServer(
		config.Config{
			AdminListenAddr:          "127.0.0.1:8081",
			AnnouncementAdminToken:   adminToken,
			AdminWebUsername:         webUser,
			AdminWebPassword:         webPass,
			AnnouncementCacheMaxAge:  300,
			AdminLoginLimitPerWindow: 10,
			RateWindow:               15 * time.Minute,
		},
		nil,
		&announcementTestLimiter{},
		nil,
		nil,
		nil,
		nil,
		nil,
		announcementStore,
		nil,
		nil,
		nil,
	)
}

func performAdminRequest(
	server *Server,
	method string,
	path string,
	body string,
	adminToken string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+adminToken)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(response, request)
	return response
}
