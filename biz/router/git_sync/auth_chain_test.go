package git_sync

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/require"

	handler "github.com/yi-nology/git-ferry/biz/handler/git_sync"
	"github.com/yi-nology/git-ferry/internal/corebridge"
)

// TestSessionAuthChain 会话 Cookie → Principal → CSRF 拦截的端到端链路。
func TestSessionAuthChain(t *testing.T) {
	svc := handler.GetSyncService()
	require.NotNil(t, svc)
	ctx := context.Background()
	username := fmt.Sprintf("session-test-%d", time.Now().UnixNano())
	u, err := svc.Auth().CreateUser(ctx, corebridge.CreateUserInput{
		Username: username, Password: "session-password-1", Role: "readonly",
	})
	require.NoError(t, err)
	token, _, err := svc.Auth().CreateSession(ctx, u.ID, "127.0.0.1", "test", time.Hour, time.Hour)
	require.NoError(t, err)

	h := server.Default()
	h.GET("/api/v1/auth/me", AuthMiddleware(), handler.Me)
	h.POST("/api/v1/auth/password", AuthMiddleware(), handler.ChangePassword)

	// 会话有效：/auth/me 返回主体。
	w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/auth/me", nil,
		ut.Header{Key: "Cookie", Value: "gf_session=" + token})
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), username)

	// 会话发 POST 不带 CSRF → 403。
	w = ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/password",
		&ut.Body{Body: strings.NewReader(`{}`), Len: 2},
		ut.Header{Key: "Content-Type", Value: "application/json"},
		ut.Header{Key: "Cookie", Value: "gf_session=" + token + "; gf_csrf=csrf-1"})
	require.Equal(t, http.StatusForbidden, w.Code)

	// 带 CSRF → 通过 CSRF（随后因缺 current_password 返回 400）。
	w = ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/password",
		&ut.Body{Body: strings.NewReader(`{}`), Len: 2},
		ut.Header{Key: "Content-Type", Value: "application/json"},
		ut.Header{Key: "X-CSRF-Token", Value: "csrf-1"},
		ut.Header{Key: "Cookie", Value: "gf_session=" + token + "; gf_csrf=csrf-1"})
	require.Equal(t, http.StatusBadRequest, w.Code)
}
