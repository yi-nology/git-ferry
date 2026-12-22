package corebridge

import (
	"os"

	"gopkg.in/yaml.v3"

	"github.com/yi-nology/git-ferry/internal/notify"
)

// ShellConfig 引擎配置 + 壳层登录/通知配置（不进 core）。
type ShellConfig struct {
	*Config
	// APIKey 公网壳默认 X-API-Key；内网壳可忽略，改用网关/SSO。
	APIKey string
	// APIKeyRole 共享 API Key 的 RBAC 角色(admin/operator/readonly),默认 admin。
	APIKeyRole string
	// OIDC 可选 JWT Bearer 鉴权(HS256)。
	OIDC *OIDCSettings
	// Auth E1 身份/会话/登录/密码/bootstrap 配置（auth 段其余部分）。
	Auth *AuthSettings
	// Notify 多通道通知（ntfy/gotify/heartbeat）。
	Notify *notify.Config
	// RunWatch 运行观察与失败自动补偿设置。
	// 独立 struct 而非 runwatch.Config:corebridge 不依赖 runwatch,避免 import 环。
	RunWatch *RunWatchSettings
	// GitServe 只读 Git Smart HTTP（局域网/灾备 clone）。
	GitServe *GitServeSettings
}

// GitServeSettings 对应 yaml git_serve 段。
type GitServeSettings struct {
	Enabled bool `yaml:"enabled"`
	// BasePath bare 仓库根目录；默认 <backup_dir>/git-serve
	BasePath string `yaml:"base_path"`
	// PublicRead true=无需鉴权（仅内网）；默认 false
	PublicRead bool `yaml:"public_read"`
}

// OIDCSettings 对应 yaml auth.oidc 段。
type OIDCSettings struct {
	Enabled     bool   `yaml:"enabled"`
	Secret      string `yaml:"secret"`
	Issuer      string `yaml:"issuer"`
	Audience    string `yaml:"audience"`
	RoleClaim   string `yaml:"role_claim"`
	UserClaim   string `yaml:"user_claim"`
	DefaultRole string `yaml:"default_role"`
}

// AuthSessionSettings 对应 yaml auth.session 段。
type AuthSessionSettings struct {
	CookieName       string `yaml:"cookie_name"`
	CSRFCookieName   string `yaml:"csrf_cookie_name"`
	IdleTTLMinutes   int    `yaml:"idle_ttl_minutes"`
	AbsoluteTTLHours int    `yaml:"absolute_ttl_hours"`
	CookieSecure     string `yaml:"cookie_secure"`
}

// AuthLoginSettings 对应 yaml auth.login 段。
type AuthLoginSettings struct {
	MaxFailures   int `yaml:"max_failures"`
	WindowMinutes int `yaml:"window_minutes"`
	IPPerMinute   int `yaml:"ip_per_minute"`
}

// AuthPasswordSettings 对应 yaml auth.password 段。
type AuthPasswordSettings struct {
	MinLength int `yaml:"min_length"`
	MaxLength int `yaml:"max_length"`
}

// AuthBootstrapSettings 对应 yaml auth.bootstrap 段。
type AuthBootstrapSettings struct {
	AdminUsername string `yaml:"admin_username"`
	PasswordEnv   string `yaml:"password_env"`
}

// AuthSettings 对应 yaml auth 段（E1 部分 + 既有 oidc）。
type AuthSettings struct {
	Session   AuthSessionSettings   `yaml:"session"`
	Login     AuthLoginSettings     `yaml:"login"`
	Password  AuthPasswordSettings  `yaml:"password"`
	Bootstrap AuthBootstrapSettings `yaml:"bootstrap"`
	OIDC      *OIDCSettings         `yaml:"oidc"`
}

// RunWatchSettings 对应 yaml runwatch 段,main 启动时转成 runwatch.Config。
type RunWatchSettings struct {
	// Mode 事件源：event(默认，订阅 core 完成事件) | poll(轮询兜底)
	Mode            string `yaml:"mode"`
	IntervalSeconds int    `yaml:"interval_seconds"`
	HistoryLimit    int    `yaml:"history_limit"`
	Retry           struct {
		MaxAutoRetries  int `yaml:"max_auto_retries"`
		CooldownMinutes int `yaml:"cooldown_minutes"`
	} `yaml:"retry"`
}

// shellOverlay 壳层专有 YAML 段。
type shellOverlay struct {
	Server struct {
		APIKey     string `yaml:"api_key"`
		APIKeyRole string `yaml:"api_key_role"`
		// TrustedProxies 可信代理网段(CIDR)。空 = 不信任任何代理头
		// (XFF 一律忽略,ClientIP=直连对端);反代/Ingress 部署必须配置,
		// 否则限流与审计看到的全是代理 IP(P2b,2026-12-20 安全深扫)。
		TrustedProxies []string `yaml:"trusted_proxies"`
	} `yaml:"server"`
	Auth     *AuthSettings     `yaml:"auth"`
	Notify   *notify.Config    `yaml:"notify"`
	RunWatch *RunWatchSettings `yaml:"runwatch"`
	GitServe *GitServeSettings `yaml:"git_serve"`
}

// LoadShellConfig 加载 core 配置，并叠加壳层 server.api_key / auth.oidc / notify / runwatch。
//
//	INTEGRATION: 环境变量 GIT_SYNC_SERVER_API_KEY（兼容部署 Secret 的 GIT_SYNC_API_KEY）
//	或 yaml server.api_key
func LoadShellConfig(path string) (*ShellConfig, error) {
	cfg, err := LoadConfig(path)
	if err != nil {
		return nil, err
	}
	overlay, err := readShellOverlay(path)
	if err != nil {
		return nil, err
	}
	// GIT_SYNC_SERVER_API_KEY 是历史主名；deploy/k8s Secret 与 README 文档使用
	// GIT_SYNC_API_KEY。两者都接受，显式 SERVER_* 优先，避免部署清单里填了 key
	// 却因变量名不匹配导致 API Key 鉴权全部 401。
	apiKey := os.Getenv("GIT_SYNC_SERVER_API_KEY")
	if apiKey == "" {
		apiKey = os.Getenv("GIT_SYNC_API_KEY")
	}
	if apiKey == "" {
		apiKey = overlay.Server.APIKey
	}
	// 拒绝已知弱默认值，防止裸部署(示例/测试密钥不得用于生产)
	switch apiKey {
	case "test-api-key-123", "dev-local-key", "change-me-to-a-strong-random-key", "change-me":
		apiKey = ""
	}
	apiKeyRole := os.Getenv("GIT_SYNC_API_KEY_ROLE")
	if apiKeyRole == "" {
		apiKeyRole = overlay.Server.APIKeyRole
	}
	var oidc *OIDCSettings
	if overlay.Auth != nil {
		oidc = overlay.Auth.OIDC
	}
	return &ShellConfig{
		Config:     cfg,
		APIKey:     apiKey,
		APIKeyRole: apiKeyRole,
		OIDC:       oidc,
		Auth:       overlay.Auth,
		Notify:     overlay.Notify,
		RunWatch:   overlay.RunWatch,
		GitServe:   overlay.GitServe,
	}, nil
}

func readShellOverlay(path string) (*shellOverlay, error) {
	data, err := os.ReadFile(path) //nolint:gosec // 启动配置路径由部署方控制
	if err != nil {
		return nil, err
	}
	var overlay shellOverlay
	if err := yaml.Unmarshal(data, &overlay); err != nil {
		return nil, err
	}
	return &overlay, nil
}
