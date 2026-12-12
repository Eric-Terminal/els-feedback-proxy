package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Config 运行时配置
type Config struct {
	Port                     string
	AdminListenAddr          string
	GitHubToken              string
	GitHubOwner              string
	GitHubRepo               string
	GitHubWebhookSecret      string
	SelfUpdateSecret         string
	SelfUpdateRepoOwner      string
	SelfUpdateRepoName       string
	SelfUpdateGitHubToken    string
	SelfUpdateServiceName    string
	SelfUpdateWorkingDir     string
	AnnouncementAdminToken   string
	AdminWebUsername         string
	AdminWebPassword         string
	AnnouncementCacheMaxAge  int
	GitHubTokenLogin         string
	DeveloperLogins          []string
	DataDir                  string
	RequiredUAKeyword        string
	RedisAddr                string
	RedisPassword            string
	RedisDB                  int
	RedisKeyPrefix           string
	TrustedProxyCIDRs        []string
	IssuesPath               string
	RateWindow               time.Duration
	ChallengeTTL             time.Duration
	TimestampSkew            time.Duration
	DuplicateWindow          time.Duration
	PoWDifficultyBits        int
	SignatureFailThreshold   int
	SignatureBlockDuration   time.Duration
	ChallengeLimitPerWindow  int
	SubmitLimitPerWindow     int
	QueryLimitPerWindow      int
	CommentLimitPerWindow    int
	AdminLoginLimitPerWindow int
	TelemetryRateLimit       int
	TelemetryRetentionDays   int
	TelemetryMaxTotalBytes   int64
	ModerationEnabled        bool
	ModerationAPIBaseURL     string
	ModerationAPIKey         string
	ModerationModel          string
	ModerationTimeout        time.Duration
	ModerationMaxRetries     int
	ModerationTemperature    float64
	GuideEnabled             bool
	GuideTokenSecret         string
	GuideUpstreamBaseURL     string
	GuideUpstreamAPIKey      string
	GuideIPConcurrency       int
	GuideRequestTimeout      time.Duration
}

// Load 从环境变量加载配置
func Load() (Config, error) {
	cfg := Config{
		Port:                     getEnv("PORT", "8080"),
		AdminListenAddr:          strings.TrimSpace(os.Getenv("ADMIN_LISTEN_ADDR")),
		GitHubToken:              os.Getenv("GITHUB_TOKEN"),
		GitHubOwner:              getEnv("GITHUB_OWNER", "Eric-Terminal"),
		GitHubRepo:               getEnv("GITHUB_REPO", "ETOS-LLM-Studio"),
		GitHubWebhookSecret:      strings.TrimSpace(os.Getenv("GITHUB_WEBHOOK_SECRET")),
		SelfUpdateSecret:         strings.TrimSpace(os.Getenv("SELF_UPDATE_SECRET")),
		SelfUpdateRepoOwner:      getEnv("SELF_UPDATE_REPO_OWNER", "Eric-Terminal"),
		SelfUpdateRepoName:       getEnv("SELF_UPDATE_REPO_NAME", "els-feedback-proxy"),
		SelfUpdateGitHubToken:    strings.TrimSpace(os.Getenv("SELF_UPDATE_GITHUB_TOKEN")),
		SelfUpdateServiceName:    getEnv("SELF_UPDATE_SERVICE_NAME", "els-feedback-proxy"),
		SelfUpdateWorkingDir:     strings.TrimSpace(os.Getenv("SELF_UPDATE_WORKING_DIR")),
		AnnouncementAdminToken:   strings.TrimSpace(os.Getenv("ANNOUNCEMENT_ADMIN_TOKEN")),
		AdminWebUsername:         strings.TrimSpace(os.Getenv("ADMIN_WEB_USERNAME")),
		AdminWebPassword:         strings.TrimSpace(os.Getenv("ADMIN_WEB_PASSWORD")),
		AnnouncementCacheMaxAge:  clampInt(getEnvAsInt("ANNOUNCEMENT_CACHE_MAX_AGE_SECONDS", 300), 30, 3600),
		GitHubTokenLogin:         strings.TrimSpace(os.Getenv("GITHUB_TOKEN_LOGIN")),
		DeveloperLogins:          getEnvAsStringSlice("DEVELOPER_GITHUB_LOGINS"),
		DataDir:                  getEnv("DATA_DIR", "./data"),
		RequiredUAKeyword:        getEnv("REQUIRED_UA_KEYWORD", "ETOS LLM Studio"),
		RedisAddr:                strings.TrimSpace(os.Getenv("REDIS_ADDR")),
		RedisPassword:            os.Getenv("REDIS_PASSWORD"),
		RedisDB:                  getEnvAsInt("REDIS_DB", 0),
		RedisKeyPrefix:           getEnv("REDIS_KEY_PREFIX", "els-feedback"),
		TrustedProxyCIDRs:        parseCommaSeparated(getEnv("TRUSTED_PROXY_CIDRS", "127.0.0.1/32,::1/128")),
		IssuesPath:               "/v1/feedback/issues",
		RateWindow:               15 * time.Minute,
		ChallengeTTL:             120 * time.Second,
		TimestampSkew:            90 * time.Second,
		DuplicateWindow:          10 * time.Minute,
		PoWDifficultyBits:        clampInt(getEnvAsInt("POW_DIFFICULTY_BITS", 20), 0, 30),
		SignatureFailThreshold:   5,
		SignatureBlockDuration:   10 * time.Minute,
		ChallengeLimitPerWindow:  getEnvAsInt("CHALLENGE_LIMIT_PER_WINDOW", 30),
		SubmitLimitPerWindow:     getEnvAsInt("SUBMIT_LIMIT_PER_WINDOW", 6),
		QueryLimitPerWindow:      getEnvAsInt("QUERY_LIMIT_PER_WINDOW", 60),
		CommentLimitPerWindow:    getEnvAsInt("COMMENT_LIMIT_PER_WINDOW", 20),
		AdminLoginLimitPerWindow: getEnvAsInt("ADMIN_LOGIN_LIMIT_PER_WINDOW", 10),
		TelemetryRateLimit:       clampInt(getEnvAsInt("TELEMETRY_RATE_LIMIT_PER_MINUTE", 30), 1, 600),
		TelemetryRetentionDays:   clampInt(getEnvAsInt("TELEMETRY_RETENTION_DAYS", 30), 1, 365),
		TelemetryMaxTotalBytes:   clampInt64(getEnvAsInt64("TELEMETRY_MAX_TOTAL_BYTES", 2<<30), 1<<20, 1<<40),
		ModerationEnabled:        getEnvAsBool("MODERATION_ENABLED", true),
		ModerationAPIBaseURL:     strings.TrimSpace(os.Getenv("MODERATION_API_BASE_URL")),
		ModerationAPIKey:         strings.TrimSpace(os.Getenv("MODERATION_API_KEY")),
		ModerationModel:          strings.TrimSpace(os.Getenv("MODERATION_MODEL")),
		ModerationTimeout:        time.Duration(clampInt(getEnvAsInt("MODERATION_TIMEOUT_SECONDS", 15), 3, 120)) * time.Second,
		ModerationMaxRetries:     clampInt(getEnvAsInt("MODERATION_MAX_RETRIES", 3), 1, 5),
		ModerationTemperature:    clampFloat(getEnvAsFloat("MODERATION_TEMPERATURE", 0), 0, 2),
		GuideEnabled:             getEnvAsBool("GUIDE_ENABLED", false),
		GuideTokenSecret:         strings.TrimSpace(os.Getenv("GUIDE_TOKEN_SECRET")),
		GuideUpstreamBaseURL:     normalizeModerationBaseURL(getEnv("GUIDE_UPSTREAM_BASE_URL", "https://api.ericterminal.com/v1")),
		GuideUpstreamAPIKey:      strings.TrimSpace(os.Getenv("GUIDE_UPSTREAM_API_KEY")),
		GuideIPConcurrency:       clampInt(getEnvAsInt("GUIDE_IP_CONCURRENCY", 1), 1, 16),
		GuideRequestTimeout:      time.Duration(clampInt(getEnvAsInt("GUIDE_REQUEST_TIMEOUT_SECONDS", 180), 30, 600)) * time.Second,
	}

	if cfg.GitHubToken == "" {
		return Config{}, errors.New("缺少 GITHUB_TOKEN")
	}
	if getEnvAsBool("ADMIN_WEB_AUTH_DISABLED", false) {
		return Config{}, errors.New("已移除 ADMIN_WEB_AUTH_DISABLED 免登录模式，请删除该配置并设置 ADMIN_WEB_USERNAME 与 ADMIN_WEB_PASSWORD")
	}
	if cfg.AnnouncementAdminToken != "" && len(cfg.AnnouncementAdminToken) < 16 {
		return Config{}, errors.New("ANNOUNCEMENT_ADMIN_TOKEN 至少需要 16 个字符")
	}
	if (cfg.AdminWebUsername == "") != (cfg.AdminWebPassword == "") {
		return Config{}, errors.New("配置管理页面登录时必须同时设置 ADMIN_WEB_USERNAME 与 ADMIN_WEB_PASSWORD")
	}
	if cfg.AdminWebUsername != "" {
		if !isValidAdminUsername(cfg.AdminWebUsername) {
			return Config{}, errors.New("ADMIN_WEB_USERNAME 长度需在 1 到 64 个字符之间且不能包含空白或控制字符")
		}
		if len(cfg.AdminWebPassword) < 12 {
			return Config{}, errors.New("ADMIN_WEB_PASSWORD 至少需要 12 个字符")
		}
	}
	if (cfg.AnnouncementAdminToken != "" || cfg.AdminWebUsername != "" || cfg.SelfUpdateSecret != "") &&
		cfg.AdminListenAddr == "" {
		return Config{}, errors.New("启用管理功能时必须配置 ADMIN_LISTEN_ADDR")
	}
	for _, trustedProxy := range cfg.TrustedProxyCIDRs {
		if _, _, err := net.ParseCIDR(trustedProxy); err != nil {
			return Config{}, fmt.Errorf("TRUSTED_PROXY_CIDRS 包含无效网段 %q", trustedProxy)
		}
	}
	if cfg.ModerationEnabled {
		if cfg.ModerationAPIBaseURL == "" {
			return Config{}, errors.New("缺少 MODERATION_API_BASE_URL")
		}
		if cfg.ModerationAPIKey == "" {
			return Config{}, errors.New("缺少 MODERATION_API_KEY")
		}
		if cfg.ModerationModel == "" {
			return Config{}, errors.New("缺少 MODERATION_MODEL")
		}
		cfg.ModerationAPIBaseURL = normalizeModerationBaseURL(cfg.ModerationAPIBaseURL)
	}
	if cfg.GuideEnabled {
		if len(cfg.GuideTokenSecret) < 32 {
			return Config{}, errors.New("GUIDE_TOKEN_SECRET 至少需要 32 个字符")
		}
		if cfg.GuideUpstreamAPIKey == "" {
			return Config{}, errors.New("缺少 GUIDE_UPSTREAM_API_KEY")
		}
		guideURL, err := url.Parse(cfg.GuideUpstreamBaseURL)
		if err != nil || guideURL.Scheme != "https" || guideURL.Host == "" {
			return Config{}, errors.New("GUIDE_UPSTREAM_BASE_URL 必须是有效的 HTTPS 地址")
		}
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getEnvAsInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvAsFloat(key string, fallback float64) float64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvAsInt64(key string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvAsBool(key string, fallback bool) bool {
	value := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if value == "" {
		return fallback
	}
	switch value {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func getEnvAsStringSlice(key string) []string {
	return parseCommaSeparated(os.Getenv(key))
}

func parseCommaSeparated(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	items := strings.Split(raw, ",")
	result := make([]string, 0, len(items))
	for _, item := range items {
		value := strings.TrimSpace(item)
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func clampInt(value, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func clampFloat(value, min, max float64) float64 {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func clampInt64(value, min, max int64) int64 {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func normalizeModerationBaseURL(raw string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimRight(cleaned, "/")
	if strings.HasSuffix(cleaned, "/v1") {
		return cleaned
	}
	return cleaned + "/v1"
}

func isValidAdminUsername(username string) bool {
	if username == "" || len(username) > 64 {
		return false
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
