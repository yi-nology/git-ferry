package git_sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoginLimiterBackoff(t *testing.T) {
	ResetLoginLimiter()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	SetLoginLimiterNow(func() time.Time { return now })
	t.Cleanup(ResetLoginLimiter)

	for i := 0; i < 5; i++ {
		require.True(t, LoginAllowed("alice", "1.2.3.4"))
		LoginFailed("alice", "1.2.3.4")
	}
	require.False(t, LoginAllowed("alice", "1.2.3.4"))
	now = now.Add(time.Second)
	require.True(t, LoginAllowed("alice", "1.2.3.4"), "1s backoff elapsed")
	LoginFailed("alice", "1.2.3.4") // 第 6 次 → 2s 退避
	require.False(t, LoginAllowed("alice", "1.2.3.4"))
	now = now.Add(time.Second)
	require.False(t, LoginAllowed("alice", "1.2.3.4"), "2s backoff not elapsed")
	now = now.Add(2 * time.Second)
	require.True(t, LoginAllowed("alice", "1.2.3.4"), "backoff elapsed")
}

func TestLoginLimiterIPWindow(t *testing.T) {
	ResetLoginLimiter()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	SetLoginLimiterNow(func() time.Time { return now })
	t.Cleanup(ResetLoginLimiter)

	for i := 0; i < authRuntime.IPPerMinute; i++ {
		name := fmt.Sprintf("u%d", i)
		require.True(t, LoginAllowed(name, "9.9.9.9"))
		LoginFailed(name, "9.9.9.9")
	}
	require.False(t, LoginAllowed("other", "9.9.9.9"), "per-IP window must block other usernames too")
	now = now.Add(time.Minute)
	require.True(t, LoginAllowed("other", "9.9.9.9"), "new minute resets IP window")
}

// TestLoginLimiterSharedAcrossReplicas 清空进程内状态后仍被拦 ⇒ 判定来自
// DB 共享存储(core login_throttles),不是本地 map。多副本部署下攻击者
// 按副本分摊尝试不能再绕过。
func TestLoginLimiterSharedAcrossReplicas(t *testing.T) {
	ctx := context.Background()
	ResetLoginLimiter()
	t.Cleanup(ResetLoginLimiter)

	const user, ip = "shared-throttle-user", "203.0.113.77"
	for i := 0; i < 5; i++ {
		LoginFailedShared(ctx, user, ip)
	}
	// 模拟"另一个副本":本地 buckets 清空,共享 DB 状态仍在。
	ResetLoginLimiter()
	allowed, retryAfter := LoginAllowedShared(ctx, user, ip)
	require.False(t, allowed, "本地状态清空后仍拒绝 ⇒ 判定来自 DB 共享限流")
	require.Greater(t, retryAfter, time.Duration(0))

	// 成功登录跨副本清零。
	LoginSucceededShared(ctx, user, ip)
	ResetLoginLimiter()
	allowed, _ = LoginAllowedShared(ctx, user, ip)
	require.True(t, allowed, "成功登录必须清零共享退避状态")
}
