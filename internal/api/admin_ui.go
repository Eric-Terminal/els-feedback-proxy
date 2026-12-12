package api

import (
	"embed"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"els-feedback-proxy/internal/buildinfo"
)

const (
	maxAdminLoginBody            = 8 << 10
	defaultAdminLoginRateLimit   = 10
	defaultAdminLoginLimitWindow = 15 * time.Minute
)

//go:embed web/*
var announcementAdminWeb embed.FS

var announcementLoginTemplate = template.Must(
	template.ParseFS(announcementAdminWeb, "web/login.html"),
)

var adminHomeTemplate = template.Must(
	template.ParseFS(announcementAdminWeb, "web/home.html"),
)

var announcementAdminTemplate = template.Must(
	template.ParseFS(announcementAdminWeb, "web/admin.html"),
)

var distributionAdminTemplate = template.Must(
	template.ParseFS(announcementAdminWeb, "web/distribution.html"),
)

var surveyAdminTemplate = template.Must(
	template.ParseFS(announcementAdminWeb, "web/survey.html"),
)

type adminPageData struct {
	Username string
	Version  string
	Commit   string
}

type adminLoginPageData struct {
	LoginFailed bool
	RateLimited bool
	Next        string
}

func (s *Server) adminHasContentStores() bool {
	return s.announcements != nil || s.distribution != nil || s.surveys != nil || s.deviceMessages != nil
}

func (s *Server) adminAPIAuthEnabled() bool {
	return strings.TrimSpace(s.cfg.AnnouncementAdminToken) != ""
}

func (s *Server) adminWebAuthEnabled() bool {
	return strings.TrimSpace(s.cfg.AdminWebUsername) != "" &&
		strings.TrimSpace(s.cfg.AdminWebPassword) != ""
}

func (s *Server) adminInterfaceEnabled() bool {
	return s.adminHasContentStores() &&
		(s.adminAPIAuthEnabled() || s.adminWebAuthEnabled()) &&
		strings.TrimSpace(s.cfg.AdminListenAddr) != ""
}

func (s *Server) registerAdminUIRoutes() {
	s.adminEngine.GET("/", s.handleAdminHomePage)
	s.adminEngine.GET("/admin", s.handleAdminHomePage)
	s.adminEngine.GET("/admin/", s.handleAdminHomePage)
	s.adminEngine.GET("/admin/announcements", s.handleAnnouncementAdminPage)
	s.adminEngine.GET("/admin/distribution", s.handleDistributionAdminPage)
	s.adminEngine.GET("/admin/surveys", s.handleSurveyAdminPage)
	s.adminEngine.GET("/admin/device-messages", s.handleDeviceMessageAdminPage)
	s.adminEngine.GET("/admin/login", func(c *gin.Context) {
		c.Redirect(http.StatusSeeOther, "/")
	})
	s.adminEngine.POST("/admin/login", s.handleAnnouncementAdminLogin)
	s.adminEngine.POST("/admin/logout", s.handleAnnouncementAdminLogout)

	// 登录页仅依赖样式表；后台业务脚本必须在建立有效会话后才允许读取。
	s.adminEngine.GET(
		"/admin/assets/admin.css",
		servePublicAdminAsset("admin.css", "text/css; charset=utf-8"),
	)
	s.adminEngine.GET(
		"/admin/assets/admin.js",
		s.serveProtectedAdminAsset("admin.js", "text/javascript; charset=utf-8"),
	)
	s.adminEngine.GET(
		"/admin/assets/distribution.js",
		s.serveProtectedAdminAsset("distribution.js", "text/javascript; charset=utf-8"),
	)
	s.adminEngine.GET(
		"/admin/assets/survey.js",
		s.serveProtectedAdminAsset("survey.js", "text/javascript; charset=utf-8"),
	)
	s.adminEngine.GET(
		"/admin/assets/device-messages.js",
		s.serveProtectedAdminAsset("device-messages.js", "text/javascript; charset=utf-8"),
	)
}

func (s *Server) handleAdminHomePage(c *gin.Context) {
	pageData, ok := s.prepareAdminPageSession(c)
	if !ok {
		return
	}
	if err := adminHomeTemplate.ExecuteTemplate(c.Writer, "home.html", pageData); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) handleAnnouncementAdminPage(c *gin.Context) {
	pageData, ok := s.prepareAdminPageSession(c)
	if !ok {
		return
	}
	if err := announcementAdminTemplate.ExecuteTemplate(c.Writer, "admin.html", pageData); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) handleDistributionAdminPage(c *gin.Context) {
	pageData, ok := s.prepareAdminPageSession(c)
	if !ok {
		return
	}
	if err := distributionAdminTemplate.ExecuteTemplate(c.Writer, "distribution.html", pageData); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) handleSurveyAdminPage(c *gin.Context) {
	pageData, ok := s.prepareAdminPageSession(c)
	if !ok {
		return
	}
	if err := surveyAdminTemplate.ExecuteTemplate(c.Writer, "survey.html", pageData); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) handleAnnouncementAdminLogin(c *gin.Context) {
	if !s.adminWebAuthEnabled() {
		writeAnnouncementAdminPageHeaders(c)
		c.String(http.StatusForbidden, "管理页面未配置登录凭据")
		return
	}
	if hasBrowserSourceMetadata(c.Request) && !isSameOriginAdminRequest(c.Request) {
		writeAnnouncementAdminPageHeaders(c)
		c.String(http.StatusForbidden, "登录请求来源无效")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAdminLoginBody)
	parseErr := c.Request.ParseForm()
	next := sanitizeAdminNextPath(c.Request.FormValue("next"))

	if !s.allowAdminLoginRate(c.ClientIP()) {
		s.renderAdminLoginPage(c, http.StatusTooManyRequests, adminLoginPageData{
			RateLimited: true,
			Next:        next,
		})
		return
	}
	if parseErr != nil {
		c.Redirect(http.StatusSeeOther, adminLoginFailureLocation(next))
		return
	}

	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := strings.TrimSpace(c.Request.FormValue("password"))
	if !s.verifyAdminWebCredentials(username, password) {
		c.Redirect(http.StatusSeeOther, adminLoginFailureLocation(next))
		return
	}

	token, expiresAt, err := s.adminSessions.issue(s.cfg.AdminWebUsername)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	s.setAdminSessionCookie(c, token, expiresAt)
	c.Redirect(http.StatusSeeOther, next)
}

func (s *Server) setAdminSessionCookie(c *gin.Context, token string, expiresAt time.Time) {
	secure := c.Request.TLS != nil
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     adminSessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(adminSessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
	clearLegacyAdminCookie(c, secure)
}

func (s *Server) handleAnnouncementAdminLogout(c *gin.Context) {
	if !isSameOriginAdminRequest(c.Request) {
		writeError(c, http.StatusForbidden, "管理请求来源无效")
		return
	}
	if cookie, err := c.Request.Cookie(adminSessionCookieName); err == nil {
		s.adminSessions.revoke(cookie.Value)
	}
	secure := c.Request.TLS != nil
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     adminSessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
	clearLegacyAdminCookie(c, secure)
	c.Redirect(http.StatusSeeOther, "/")
}

func clearLegacyAdminCookie(c *gin.Context, secure bool) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     legacyAnnouncementAdminCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) prepareAdminPageSession(c *gin.Context) (adminPageData, bool) {
	writeAnnouncementAdminPageHeaders(c)
	if !s.adminWebAuthEnabled() {
		c.String(http.StatusForbidden, "管理页面未配置登录凭据")
		return adminPageData{}, false
	}
	if username, ok := s.authenticatedAdminWebUser(c.Request); ok {
		return s.adminPageData(username), true
	}

	s.renderAdminLoginPage(c, http.StatusUnauthorized, adminLoginPageData{
		LoginFailed: c.Query("login") == "failed",
		Next:        sanitizeAdminNextPath(c.Request.URL.Path),
	})
	return adminPageData{}, false
}

func (s *Server) renderAdminLoginPage(c *gin.Context, status int, data adminLoginPageData) {
	writeAnnouncementAdminPageHeaders(c)
	c.Status(status)
	if err := announcementLoginTemplate.ExecuteTemplate(c.Writer, "login.html", data); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) adminPageData(username string) adminPageData {
	return adminPageData{
		Username: username,
		Version:  buildinfo.Version,
		Commit:   buildinfo.Commit,
	}
}

func (s *Server) requireAdmin(c *gin.Context) {
	if s.adminBearerIsValid(c.Request) {
		c.Next()
		return
	}
	if _, ok := s.authenticatedAdminWebUser(c.Request); !ok {
		c.Header("Cache-Control", "no-store")
		writeError(c, http.StatusUnauthorized, "管理会话无效或已过期")
		c.Abort()
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead &&
		!isSameOriginAdminRequest(c.Request) {
		c.Header("Cache-Control", "no-store")
		writeError(c, http.StatusForbidden, "管理请求来源无效")
		c.Abort()
		return
	}
	c.Next()
}

func (s *Server) verifyAdminWebCredentials(username, password string) bool {
	expectedUser := strings.TrimSpace(s.cfg.AdminWebUsername)
	expectedPass := strings.TrimSpace(s.cfg.AdminWebPassword)
	// 同时计算两项摘要比对，避免通过耗时差异探测合法用户名。
	userMatch := constantTimeStringEqual(username, expectedUser)
	passMatch := constantTimeStringEqual(password, expectedPass)
	return expectedUser != "" && expectedPass != "" && userMatch && passMatch
}

func (s *Server) authenticatedAdminWebUser(request *http.Request) (string, bool) {
	if !s.adminWebAuthEnabled() || s.adminSessions == nil {
		return "", false
	}
	cookie, err := request.Cookie(adminSessionCookieName)
	if err != nil {
		return "", false
	}
	return s.adminSessions.authenticate(cookie.Value)
}

func (s *Server) adminBearerIsValid(request *http.Request) bool {
	expected := strings.TrimSpace(s.cfg.AnnouncementAdminToken)
	if expected == "" {
		return false
	}
	authorization := strings.TrimSpace(request.Header.Get("Authorization"))
	if len(authorization) < 8 || !strings.EqualFold(authorization[:7], "Bearer ") {
		return false
	}
	provided := strings.TrimSpace(authorization[7:])
	return provided != "" && constantTimeStringEqual(provided, expected)
}

func (s *Server) allowAdminLoginRate(clientIP string) bool {
	limit := s.cfg.AdminLoginLimitPerWindow
	if limit <= 0 {
		limit = defaultAdminLoginRateLimit
	}
	window := s.cfg.RateWindow
	if window <= 0 {
		window = defaultAdminLoginLimitWindow
	}
	if s.limiter != nil {
		return s.limiter.Allow("admin-web-login:"+clientIP, limit, window)
	}
	if s.telemetryLimiter != nil {
		return s.telemetryLimiter.Allow("admin-web-login:"+clientIP, limit, window)
	}
	return true
}

func sanitizeAdminNextPath(raw string) string {
	switch strings.TrimSpace(raw) {
	case "/", "/admin", "/admin/":
		return "/"
	case "/admin/announcements",
		"/admin/distribution",
		"/admin/surveys",
		"/admin/device-messages":
		return strings.TrimSpace(raw)
	default:
		return "/"
	}
}

func adminLoginFailureLocation(next string) string {
	target := sanitizeAdminNextPath(next)
	if target == "/" {
		return "/?login=failed"
	}
	return target + "?login=failed"
}

func hasBrowserSourceMetadata(request *http.Request) bool {
	return strings.TrimSpace(request.Header.Get("Sec-Fetch-Site")) != "" ||
		strings.TrimSpace(request.Header.Get("Origin")) != "" ||
		strings.TrimSpace(request.Header.Get("Referer")) != ""
}

func isSameOriginAdminRequest(request *http.Request) bool {
	secFetchSite := strings.TrimSpace(request.Header.Get("Sec-Fetch-Site"))
	if secFetchSite != "" && !strings.EqualFold(secFetchSite, "same-origin") {
		return false
	}

	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin != "" && !strings.EqualFold(origin, "null") {
		parsed, err := url.Parse(origin)
		return err == nil && strings.EqualFold(parsed.Host, request.Host)
	}

	if referer := strings.TrimSpace(request.Header.Get("Referer")); referer != "" {
		parsed, err := url.Parse(referer)
		return err == nil && strings.EqualFold(parsed.Host, request.Host)
	}

	// Chromium 在隐私策略抑制 Referer 时会将同源表单 POST 的 Origin 序列化为 "null"，
	// 此时仅在浏览器内核明确标记 Sec-Fetch-Site: same-origin 时放行，跨站 Origin: null 仍拒绝。
	return strings.EqualFold(secFetchSite, "same-origin")
}

func servePublicAdminAsset(name, contentType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		data, err := announcementAdminWeb.ReadFile("web/" + name)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "private, no-cache")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, contentType, data)
	}
}

func (s *Server) serveProtectedAdminAsset(name, contentType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		if _, ok := s.authenticatedAdminWebUser(c.Request); !ok {
			c.Status(http.StatusUnauthorized)
			return
		}
		data, err := announcementAdminWeb.ReadFile("web/" + name)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Data(http.StatusOK, contentType, data)
	}
}

func writeAnnouncementAdminPageHeaders(c *gin.Context) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Security-Policy", strings.Join([]string{
		"default-src 'none'",
		"style-src 'self'",
		"script-src 'self'",
		"connect-src 'self'",
		"img-src 'self' data:",
		"form-action 'self'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	}, "; "))
	c.Header("Referrer-Policy", "same-origin")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}
