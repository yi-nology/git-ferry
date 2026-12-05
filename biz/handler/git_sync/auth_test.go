package git_sync

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

func TestLoginRejectsWrongPassword(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	username := fmt.Sprintf("login-test-%d", time.Now().UnixNano())
	_, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: username, Password: "login-password-1", Role: "readonly",
	})
	require.NoError(t, err)

	h := server.New()
	h.POST("/api/v1/auth/login", Login)
	body := fmt.Sprintf(`{"username":%q,"password":"wrong-password"}`, username)
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/login",
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.NotContains(t, w.Body.String(), "not found", "不得泄漏用户是否存在")
}

func TestLoginSuccessSetsCookies(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	username := fmt.Sprintf("login-ok-%d", time.Now().UnixNano())
	_, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: username, Password: "login-password-1", Role: "readonly",
	})
	require.NoError(t, err)

	h := server.New()
	h.POST("/api/v1/auth/login", Login)
	body := fmt.Sprintf(`{"username":%q,"password":"login-password-1"}`, username)
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/login",
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Equal(t, http.StatusOK, w.Code)
	allCookies := ""
	for _, v := range w.Header().PeekAll("Set-Cookie") {
		allCookies += string(v)
	}
	require.Contains(t, allCookies, "gf_session=")
	require.Contains(t, allCookies, "gf_csrf=")
	require.Contains(t, w.Body.String(), `"role":"readonly"`)
}

func TestRecordAuditUsesPrincipal(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	c := &app.RequestContext{}
	c.Request.Header.SetMethod("POST")
	c.Response.Header.Set("X-Request-ID", "req-1")
	SetPrincipal(c, authz.Principal{
		UserID: 42, Username: "alice", DisplayName: "Alice", Role: RoleOperator, Source: "session",
	})
	RecordSecurityEvent(c, "auth.csrf_denied", "auth", "csrf", "test")

	logs, _, err := svc.ListOperations(context.Background(), 0, 1, &corebridge.OperationLogFilter{})
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	e := logs[0]
	require.Equal(t, uint(42), e.ActorUserID)
	require.Equal(t, "session", e.ActorSource)
	require.Equal(t, "req-1", e.RequestID)
	require.Contains(t, e.Actor, "@alice")
}
