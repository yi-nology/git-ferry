package git_sync

import (
	"sync"
	"time"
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
