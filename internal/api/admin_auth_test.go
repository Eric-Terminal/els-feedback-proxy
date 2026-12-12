package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"els-feedback-proxy/internal/config"
	"els-feedback-proxy/internal/store"
)

func findCookieByName(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func loginTestAdminWeb(t *testing.T, server *Server, username, password, next string) *http.Cookie {
	t.Helper()
	form := url.Values{
		"username": {username},
		"password": {password},
		"next":     {next},
	}
	request := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(response, request)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("测试网页登录失败: status=%d body=%s", response.Code, response.Body.String())
	}
	cookie := findCookieByName(response.Result().Cookies(), adminSessionCookieName)
	if cookie == nil || cookie.Value == "" {
		t.Fatalf("测试网页登录未返回会话 Cookie")
	}
	return cookie
}

func TestAdminZeroTrustCredentialIsolationAndSessionRevocation(t *testing.T) {
	const (
		cliToken = "cli-token-secret-12345"
		webUser  = "eric"
		webPass  = "web-secret-password-987"
	)

	dataDir := t.TempDir()
	announcements, err := store.NewAnnouncementStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	distribution, err := store.NewDistributionStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	surveys, err := store.NewSurveyStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	server := NewServer(
		config.Config{
			DataDir:                  dataDir,
			AdminListenAddr:          "127.0.0.1:8521",
			AnnouncementAdminToken:   cliToken,
			AdminWebUsername:         webUser,
			AdminWebPassword:         webPass,
			AdminLoginLimitPerWindow: 20,
			RateWindow:               15 * time.Minute,
		},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		announcements,
		distribution,
		surveys,
		nil,
	)

	// 1. 未登录时：所有管理页面与后台 JS 脚本均返回 401，仅登录页 CSS 可读取。
	for _, page := range []string{
		"/",
		"/admin",
		"/admin/announcements",
		"/admin/surveys",
		"/admin/device-messages",
		"/admin/distribution",
	} {
		resp := httptest.NewRecorder()
		server.adminEngine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, page, nil))
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("未登录访问 %s 应返回 401，实际 %d", page, resp.Code)
		}
	}
	for _, asset := range []string{
		"/admin/assets/admin.js",
		"/admin/assets/distribution.js",
		"/admin/assets/survey.js",
		"/admin/assets/device-messages.js",
	} {
		resp := httptest.NewRecorder()
		server.adminEngine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, asset, nil))
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("未登录访问后台脚本 %s 应返回 401，实际 %d", asset, resp.Code)
		}
	}
	cssResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(cssResp, httptest.NewRequest(http.MethodGet, "/admin/assets/admin.css", nil))
	if cssResp.Code != http.StatusOK {
		t.Fatalf("登录页样式表应允许读取，实际 %d", cssResp.Code)
	}

	// 2. CLI Token 不能用于网页登录；网页密码也不能作为 Bearer Token 调用 API。
	tokenAsPassForm := url.Values{
		"username": {webUser},
		"password": {cliToken},
		"next":     {"/admin/surveys"},
	}
	badLoginReq := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(tokenAsPassForm.Encode()))
	badLoginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badLoginResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(badLoginResp, badLoginReq)
	if badLoginResp.Code != http.StatusSeeOther || badLoginResp.Header().Get("Location") != "/admin/surveys?login=failed" {
		t.Fatalf("使用 CLI Token 登录网页应失败并回到原路径提示，实际 status=%d location=%q", badLoginResp.Code, badLoginResp.Header().Get("Location"))
	}
	if findCookieByName(badLoginResp.Result().Cookies(), adminSessionCookieName) != nil {
		t.Fatal("登录失败不应签发会话 Cookie")
	}

	passAsBearerResp := performAdminRequest(server, http.MethodGet, "/v1/admin/announcements", "", webPass)
	if passAsBearerResp.Code != http.StatusUnauthorized {
		t.Fatalf("网页密码不能用作 API Bearer Token，实际 %d", passAsBearerResp.Code)
	}
	cliBearerResp := performAdminRequest(server, http.MethodGet, "/v1/admin/announcements", "", cliToken)
	if cliBearerResp.Code != http.StatusOK {
		t.Fatalf("CLI Bearer Token 应可正常访问管理 API，实际 %d", cliBearerResp.Code)
	}

	// 3. 校验恶意 next 参数不会造成开放重定向。
	openRedirectForm := url.Values{
		"username": {webUser},
		"password": {webPass},
		"next":     {"//evil.example/phish"},
	}
	redirectReq := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(openRedirectForm.Encode()))
	redirectReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	redirectResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(redirectResp, redirectReq)
	if redirectResp.Code != http.StatusSeeOther || redirectResp.Header().Get("Location") != "/" {
		t.Fatalf("非法 next 地址应回退到根路径，实际 status=%d location=%q", redirectResp.Code, redirectResp.Header().Get("Location"))
	}

	// 4. 正常登录后可访问各页面与后台脚本；退出登录后服务端立即吊销原会话令牌。
	sessionCookie := loginTestAdminWeb(t, server, webUser, webPass, "/admin/device-messages")
	for _, protectedPath := range []string{
		"/",
		"/admin/announcements",
		"/admin/surveys",
		"/admin/device-messages",
		"/admin/distribution",
		"/admin/assets/admin.js",
		"/admin/assets/device-messages.js",
		"/v1/admin/announcements",
	} {
		req := httptest.NewRequest(http.MethodGet, protectedPath, nil)
		req.AddCookie(sessionCookie)
		resp := httptest.NewRecorder()
		server.adminEngine.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("已登录会话访问 %s 应返回 200，实际 %d", protectedPath, resp.Code)
		}
	}

	// 跨站退出应被拒绝。
	csrfLogoutReq := httptest.NewRequest(http.MethodPost, "/admin/logout", nil)
	csrfLogoutReq.Host = "192.168.31.102:8521"
	csrfLogoutReq.Header.Set("Origin", "https://attacker.example")
	csrfLogoutReq.AddCookie(sessionCookie)
	csrfLogoutResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(csrfLogoutResp, csrfLogoutReq)
	if csrfLogoutResp.Code != http.StatusForbidden {
		t.Fatalf("跨站退出请求应返回 403，实际 %d", csrfLogoutResp.Code)
	}

	// 同源退出后，继续重放已截获的原 Cookie 必须立即失效。
	logoutReq := httptest.NewRequest(http.MethodPost, "/admin/logout", nil)
	logoutReq.Host = "192.168.31.102:8521"
	logoutReq.Header.Set("Origin", "http://192.168.31.102:8521")
	logoutReq.AddCookie(sessionCookie)
	logoutResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(logoutResp, logoutReq)
	if logoutResp.Code != http.StatusSeeOther {
		t.Fatalf("同源退出应返回 303，实际 %d", logoutResp.Code)
	}

	replayPageReq := httptest.NewRequest(http.MethodGet, "/admin/device-messages", nil)
	replayPageReq.AddCookie(sessionCookie)
	replayPageResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(replayPageResp, replayPageReq)
	if replayPageResp.Code != http.StatusUnauthorized {
		t.Fatalf("已退出吊销的 Cookie 重放访问页面应返回 401，实际 %d", replayPageResp.Code)
	}

	replayAPIReq := httptest.NewRequest(http.MethodGet, "/v1/admin/device-messages", nil)
	replayAPIReq.AddCookie(sessionCookie)
	replayAPIResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(replayAPIResp, replayAPIReq)
	if replayAPIResp.Code != http.StatusUnauthorized {
		t.Fatalf("已退出吊销的 Cookie 重放访问管理 API 应返回 401，实际 %d", replayAPIResp.Code)
	}
}

func TestAdminWebFailClosedWhenOnlyCLITokenConfigured(t *testing.T) {
	announcements, err := store.NewAnnouncementStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(
		config.Config{
			AdminListenAddr:        "127.0.0.1:8521",
			AnnouncementAdminToken: "cli-only-token-123456",
		},
		nil, nil, nil, nil, nil, nil, nil, announcements, nil, nil, nil,
	)

	pageResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(pageResp, httptest.NewRequest(http.MethodGet, "/", nil))
	if pageResp.Code != http.StatusForbidden {
		t.Fatalf("未配置网页凭据时访问管理页面应返回 403，实际 %d", pageResp.Code)
	}

	loginForm := url.Values{"username": {"admin"}, "password": {"cli-only-token-123456"}}
	loginReq := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(loginForm.Encode()))
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(loginResp, loginReq)
	if loginResp.Code != http.StatusForbidden {
		t.Fatalf("未配置网页凭据时提交网页登录应返回 403，实际 %d", loginResp.Code)
	}

	cliResp := performAdminRequest(server, http.MethodGet, "/v1/admin/announcements", "", "cli-only-token-123456")
	if cliResp.Code != http.StatusOK {
		t.Fatalf("仅配置 CLI Token 时管理 API 仍应支持 Bearer 访问，实际 %d", cliResp.Code)
	}
}

func TestAdminWebLoginRateLimitingFallbackAndSessionExpiry(t *testing.T) {
	announcements, err := store.NewAnnouncementStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(
		config.Config{
			AdminListenAddr:          "127.0.0.1:8521",
			AdminWebUsername:         "eric",
			AdminWebPassword:         "web-secret-password-987",
			AdminLoginLimitPerWindow: 2,
			RateWindow:               15 * time.Minute,
		},
		nil, nil, nil, nil, nil, nil, nil, announcements, nil, nil, nil,
	)

	current := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	server.adminSessions.now = func() time.Time { return current }

	cookie := loginTestAdminWeb(t, server, "eric", "web-secret-password-987", "/")
	if _, ok := server.adminSessions.authenticate(cookie.Value); !ok {
		t.Fatal("新签发会话应当有效")
	}

	current = current.Add(adminSessionTTL + time.Second)
	if _, ok := server.adminSessions.authenticate(cookie.Value); ok {
		t.Fatal("超过有效期的管理会话应当自动失效")
	}

	// 同一来源 IP 连续尝试超过上限（2 次）后，第 3 次必须触发 429 限流。
	for attempt := 1; attempt <= 3; attempt++ {
		form := url.Values{"username": {"eric"}, "password": {"wrong-password"}}
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
		req.RemoteAddr = "192.168.31.101:54321"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp := httptest.NewRecorder()
		server.adminEngine.ServeHTTP(resp, req)
		if attempt <= 2 && resp.Code != http.StatusSeeOther {
			t.Fatalf("限流阈值内密码错误应返回 303，实际 %d", resp.Code)
		}
		if attempt == 3 && (resp.Code != http.StatusTooManyRequests || !strings.Contains(resp.Body.String(), "过于频繁")) {
			t.Fatalf("超出登录尝试上限应返回 429 限流页面，实际 status=%d body=%s", resp.Code, resp.Body.String())
		}
	}
}

func TestAdminBrowserNullOriginFormNavigationAndCrossSiteRejection(t *testing.T) {
	announcements, err := store.NewAnnouncementStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(
		config.Config{
			AdminListenAddr:          "192.168.31.102:8521",
			AdminWebUsername:         "eric",
			AdminWebPassword:         "web-secret-password-987",
			AdminLoginLimitPerWindow: 20,
			RateWindow:               15 * time.Minute,
		},
		nil, nil, nil, nil, nil, nil, nil, announcements, nil, nil, nil,
	)

	// 1. 直接 GET /admin/login 应平滑重定向回首页，页面头使用 Referrer-Policy: same-origin。
	getLoginResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(getLoginResp, httptest.NewRequest(http.MethodGet, "/admin/login", nil))
	if getLoginResp.Code != http.StatusSeeOther || getLoginResp.Header().Get("Location") != "/" {
		t.Fatalf("GET /admin/login 应 303 跳转回 /，实际 status=%d location=%q", getLoginResp.Code, getLoginResp.Header().Get("Location"))
	}

	homeResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(homeResp, httptest.NewRequest(http.MethodGet, "/", nil))
	if gotPolicy := homeResp.Header().Get("Referrer-Policy"); gotPolicy != "same-origin" {
		t.Fatalf("管理页面 Referrer-Policy 应为 same-origin，实际 %q", gotPolicy)
	}

	// 2. 跨站网页伪造 Origin: null（浏览器标记 Sec-Fetch-Site: cross-site，或无 Sec-Fetch-Site）必须被 403 拒绝。
	form := url.Values{"username": {"eric"}, "password": {"web-secret-password-987"}}
	for _, secFetchSite := range []string{"cross-site", "same-site", ""} {
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
		req.Host = "192.168.31.102:8521"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "null")
		if secFetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", secFetchSite)
		}
		resp := httptest.NewRecorder()
		server.adminEngine.ServeHTTP(resp, req)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("非同源 Origin: null (Sec-Fetch-Site=%q) 登录请求应被 403 拒绝，实际 %d", secFetchSite, resp.Code)
		}
	}

	// 3. Chromium 在隐私策略抑制 Referer 时发送的同源表单（Origin: null + Sec-Fetch-Site: same-origin）必须正常放行。
	sameOriginLoginReq := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	sameOriginLoginReq.Host = "192.168.31.102:8521"
	sameOriginLoginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	sameOriginLoginReq.Header.Set("Origin", "null")
	sameOriginLoginReq.Header.Set("Sec-Fetch-Site", "same-origin")
	sameOriginLoginResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(sameOriginLoginResp, sameOriginLoginReq)
	if sameOriginLoginResp.Code != http.StatusSeeOther {
		t.Fatalf("同源 Origin: null + Sec-Fetch-Site: same-origin 登录应返回 303，实际 %d body=%s", sameOriginLoginResp.Code, sameOriginLoginResp.Body.String())
	}
	cookie := findCookieByName(sameOriginLoginResp.Result().Cookies(), adminSessionCookieName)
	if cookie == nil {
		t.Fatal("同源表单登录未签发会话 Cookie")
	}

	sameOriginLogoutReq := httptest.NewRequest(http.MethodPost, "/admin/logout", nil)
	sameOriginLogoutReq.Host = "192.168.31.102:8521"
	sameOriginLogoutReq.Header.Set("Origin", "null")
	sameOriginLogoutReq.Header.Set("Sec-Fetch-Site", "same-origin")
	sameOriginLogoutReq.AddCookie(cookie)
	sameOriginLogoutResp := httptest.NewRecorder()
	server.adminEngine.ServeHTTP(sameOriginLogoutResp, sameOriginLogoutReq)
	if sameOriginLogoutResp.Code != http.StatusSeeOther {
		t.Fatalf("同源 Origin: null + Sec-Fetch-Site: same-origin 退出应返回 303，实际 %d", sameOriginLogoutResp.Code)
	}
}
