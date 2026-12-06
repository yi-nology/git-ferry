package git_sync

import (
	"context"
	"sync"
	"time"

	"github.com/oekit/logx"
	coreservice "github.com/yi-nology/git-ferry-core/service"
)

type loginBucket struct {
	failures     int
	blockedUntil time.Time
	last         time.Time
}

type ipWindow struct {
	count int
	start time.Time
}

var (
	loginLimiterMu  sync.Mutex
	loginLimiterNow = time.Now
	loginBuckets    = map[string]*loginBucket{}
	loginIPWindows  = map[string]*ipWindow{}
	lastLoginSweep  time.Time
)

// ResetLoginLimiter 测试/配置重载用。
func ResetLoginLimiter() {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	loginBuckets = map[string]*loginBucket{}
	loginIPWindows = map[string]*ipWindow{}
	loginLimiterNow = time.Now
}

// SetLoginLimiterNow 测试注入时钟。
func SetLoginLimiterNow(fn func() time.Time) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	loginLimiterNow = fn
}

func loginBucketKey(username, ip string) string { return username + "|" + ip }

// ===== 跨副本共享限流(DB,core 侧实现) =====
//
// 进程内 map 只能约束单副本:多副本部署时攻击者把尝试分摊到各副本即可
// 绕过。core 的 login_throttles 表(scope+key_hash 唯一索引)让所有副本
// 共享 IP 分钟窗口与 username|ip 指数退避,不需要额外引入 Redis。
//
// 降级策略:DB 不可用时回退进程内限流并告警 —— 限流存储故障不应让
// 所有人无法登录;本地桶仍提供单副本防护。

func loginThrottlePolicy() coreservice.LoginThrottlePolicy {
	return coreservice.LoginThrottlePolicy{
		MaxFailures: authRuntime.MaxFailures,
		Window:      time.Duration(authRuntime.WindowMinutes) * time.Minute,
		IPPerMinute: authRuntime.IPPerMinute,
	}
}

// LoginAllowedShared 优先 DB 共享判定;存储不可用降级本地。
func LoginAllowedShared(ctx context.Context, username, ip string) (bool, time.Duration) {
	if svc := GetSyncService(); svc != nil && svc.Auth() != nil {
		res, err := svc.Auth().LoginAllowed(ctx, username, ip, loginThrottlePolicy())
		if err == nil {
			return res.Allowed, res.RetryAfter
		}
		logx.Warn("分布式登录限流不可用,降级进程内限流", "error", err)
	}
	return LoginAllowed(username, ip), 0
}

// LoginFailedShared 记录失败:本地桶始终记账(供降级用),DB 尽力而为。
func LoginFailedShared(ctx context.Context, username, ip string) {
	LoginFailed(username, ip)
	if svc := GetSyncService(); svc != nil && svc.Auth() != nil {
		if err := svc.Auth().LoginFailed(ctx, username, ip, loginThrottlePolicy()); err != nil {
			logx.Warn("分布式登录限流记账失败", "error", err)
		}
	}
}

// LoginSucceededShared 成功登录:本地与 DB 都清零。
func LoginSucceededShared(ctx context.Context, username, ip string) {
	LoginSucceeded(username, ip)
	if svc := GetSyncService(); svc != nil && svc.Auth() != nil {
		if err := svc.Auth().LoginSucceeded(ctx, username, ip); err != nil {
			logx.Warn("分布式登录限流清零失败", "error", err)
		}
	}
}

// sweepLocked 定期淘汰陈旧桶，避免大量随机 username/IP 把内存撑大。
func sweepLocked(now time.Time) {
	if now.Sub(lastLoginSweep) < 5*time.Minute {
		return
	}
	lastLoginSweep = now
	window := time.Duration(authRuntime.WindowMinutes) * time.Minute
	if window <= 0 {
		window = 15 * time.Minute
	}
	for k, b := range loginBuckets {
		if now.Sub(b.last) > 2*window {
			delete(loginBuckets, k)
		}
	}
	for ip, w := range loginIPWindows {
		if now.Sub(w.start) > 2*time.Minute {
			delete(loginIPWindows, ip)
		}
	}
}

// LoginAllowed 检查 IP 分钟窗口与 username|ip 退避。
func LoginAllowed(username, ip string) bool {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	now := loginLimiterNow()
	sweepLocked(now)
	w := loginIPWindows[ip]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &ipWindow{start: now}
		loginIPWindows[ip] = w
	}
	if w.count >= authRuntime.IPPerMinute {
		return false
	}
	b := loginBuckets[loginBucketKey(username, ip)]
	if b != nil && now.Before(b.blockedUntil) {
		return false
	}
	return true
}

// LoginFailed 记录一次失败：5 次后指数退避（1s→2s→…→60s）。
func LoginFailed(username, ip string) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	now := loginLimiterNow()
	sweepLocked(now)
	if w := loginIPWindows[ip]; w != nil {
		w.count++
	}
	key := loginBucketKey(username, ip)
	b := loginBuckets[key]
	if b == nil || now.Sub(b.last) > time.Duration(authRuntime.WindowMinutes)*time.Minute {
		b = &loginBucket{}
		loginBuckets[key] = b
	}
	b.failures++
	b.last = now
	if b.failures >= authRuntime.MaxFailures {
		n := b.failures - authRuntime.MaxFailures
		if n > 6 {
			n = 6
		}
		backoff := time.Duration(1<<uint(n)) * time.Second
		if backoff > time.Minute {
			backoff = time.Minute
		}
		b.blockedUntil = now.Add(backoff)
	}
}

// LoginSucceeded 清零该 username|ip 的失败计数。
func LoginSucceeded(username, ip string) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	delete(loginBuckets, loginBucketKey(username, ip))
}
