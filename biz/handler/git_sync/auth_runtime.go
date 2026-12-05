package git_sync

import "time"

// AuthRuntime 壳层认证运行时配置（main 启动时注入）。
type AuthRuntime struct {
	SessionCookie  string
	CSRFCookie     string
	IdleTTL        time.Duration
	AbsoluteTTL    time.Duration
	CookieSecure   string // auto|true|false
	MaxFailures    int
	WindowMinutes  int
	IPPerMinute    int
	MinPasswordLen int
	MaxPasswordLen int
}

var authRuntime = AuthRuntime{
	SessionCookie: "gf_session", CSRFCookie: "gf_csrf",
	IdleTTL: 8 * time.Hour, AbsoluteTTL: 168 * time.Hour, CookieSecure: "auto",
	MaxFailures: 5, WindowMinutes: 15, IPPerMinute: 30,
	MinPasswordLen: 12, MaxPasswordLen: 128,
}

// SetAuthRuntime 由 main 注入配置；零值字段保持默认。
//
//nolint:gocritic // 配置对象值传递，调用方无需关心生命周期
func SetAuthRuntime(cfg AuthRuntime) {
	if cfg.SessionCookie != "" {
		authRuntime.SessionCookie = cfg.SessionCookie
	}
	if cfg.CSRFCookie != "" {
		authRuntime.CSRFCookie = cfg.CSRFCookie
	}
	if cfg.IdleTTL > 0 {
		authRuntime.IdleTTL = cfg.IdleTTL
	}
	if cfg.AbsoluteTTL > 0 {
		authRuntime.AbsoluteTTL = cfg.AbsoluteTTL
	}
	if cfg.CookieSecure != "" {
		authRuntime.CookieSecure = cfg.CookieSecure
	}
	if cfg.MaxFailures > 0 {
		authRuntime.MaxFailures = cfg.MaxFailures
	}
	if cfg.WindowMinutes > 0 {
		authRuntime.WindowMinutes = cfg.WindowMinutes
	}
	if cfg.IPPerMinute > 0 {
		authRuntime.IPPerMinute = cfg.IPPerMinute
	}
	if cfg.MinPasswordLen > 0 {
		authRuntime.MinPasswordLen = cfg.MinPasswordLen
	}
	if cfg.MaxPasswordLen > 0 {
		authRuntime.MaxPasswordLen = cfg.MaxPasswordLen
	}
}

func AuthRuntimeConfig() AuthRuntime { return authRuntime }
