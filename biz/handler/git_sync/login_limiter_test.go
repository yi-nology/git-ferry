package git_sync

import (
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
