package git_sync

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"github.com/oekit/pkg/errors"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/service"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type authMeDTO struct {
	ID                 uint     `json:"id"`
	Username           string   `json:"username"`
	DisplayName        string   `json:"display_name"`
	Email              string   `json:"email,omitempty"`
	Role               string   `json:"role"`
	Source             string   `json:"source"`
	MustChangePassword bool     `json:"must_change_password"`
	Capabilities       []string `json:"capabilities"`
	// Projects 项目级角色（E2）：项目 ID（十进制字符串）→ 角色。
	Projects map[string]string `json:"projects,omitempty"`
}

type loginResponse struct {
	authMeDTO
	CSRFToken string    `json:"csrf_token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func capabilities(role string) []string {
	switch authz.ParseRole(role) {
	case authz.RoleAdmin:
		return []string{"read", "write", "manage"}
	case authz.RoleOperator:
		return []string{"read", "write"}
	default:
		return []string{"read"}
	}
}

func authMeDTOFromUser(u *model.User, role, source string) authMeDTO {
	return authMeDTO{
		ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email,
		Role: role, Source: source, MustChangePassword: u.MustChangePassword,
		Capabilities: capabilities(role),
	}
}

func projectRolesDTO(projects map[uint]authz.Role) map[string]string {
	if len(projects) == 0 {
		return nil
	}
	out := make(map[string]string, len(projects))
	for id, r := range projects {
		out[strconv.FormatUint(uint64(id), 10)] = string(r)
	}
	return out
}

// projectRoleNamesDTO 把 core 返回的 map[uint]string 转成 JSON 键为字符串的形态。
func projectRoleNamesDTO(projects map[uint]string) map[string]string {
	if len(projects) == 0 {
		return nil
	}
	out := make(map[string]string, len(projects))
	for id, r := range projects {
		out[strconv.FormatUint(uint64(id), 10)] = r
	}
	return out
}

//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func principalDTO(p authz.Principal) authMeDTO {
	return authMeDTO{
		ID: p.UserID, Username: p.Username, DisplayName: p.DisplayName,
		Role: string(p.Role), Source: p.Source, MustChangePassword: p.MustChange,
		Capabilities: capabilities(string(p.Role)),
		Projects:     projectRolesDTO(p.Projects),
	}
}

func newCSRFToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func cookieSecure(c *app.RequestContext) bool {
	switch authRuntime.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	}
	if strings.EqualFold(string(c.GetHeader("X-Forwarded-Proto")), "https") {
		return true
	}
	if strings.EqualFold(string(c.GetHeader("X-Forwarded-Ssl")), "on") {
		return true
	}
	return strings.EqualFold(string(c.Request.Scheme()), "https")
}

func setSessionCookies(c *app.RequestContext, token, csrf string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	secure := cookieSecure(c)
	c.SetCookie(authRuntime.SessionCookie, token, maxAge, "/", "", protocol.CookieSameSiteLaxMode, secure, true)
	c.SetCookie(authRuntime.CSRFCookie, csrf, maxAge, "/", "", protocol.CookieSameSiteLaxMode, secure, false)
}

func clearSessionCookies(c *app.RequestContext) {
	secure := cookieSecure(c)
	c.SetCookie(authRuntime.SessionCookie, "", -1, "/", "", protocol.CookieSameSiteLaxMode, secure, true)
	c.SetCookie(authRuntime.CSRFCookie, "", -1, "/", "", protocol.CookieSameSiteLaxMode, secure, false)
}

// Login 本地账号登录：校验 → 建会话 → 下发 Cookie。
func Login(ctx context.Context, c *app.RequestContext) {
	var req loginRequest
	if err := c.BindJSON(&req); err != nil || strings.TrimSpace(req.Username) == "" || req.Password == "" {
		response.Biz(c, response.NewBizError(400, "username and password are required"))
		return
	}
	ip := c.ClientIP()
	allowed, retryAfter := LoginAllowedShared(ctx, req.Username, ip)
	if !allowed {
		if retryAfter > 0 {
			secs := int(retryAfter.Seconds())
			if secs < 1 {
				secs = 1
			}
			c.Header("Retry-After", strconv.Itoa(secs))
		}
		RecordLoginAudit(c, req.Username, 0, "failed", "rate_limited")
		response.Biz(c, response.NewBizError(429, "too many attempts, try later"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	u, err := svc.Auth().Authenticate(ctx, req.Username, req.Password)
	if err != nil {
		LoginFailedShared(ctx, req.Username, ip)
		RecordLoginAudit(c, req.Username, 0, "failed", "invalid_credentials")
		response.Biz(c, response.NewBizError(401, "invalid credentials"))
		return
	}
	LoginSucceededShared(ctx, req.Username, ip)
	token, sess, err := svc.Auth().CreateSession(ctx, u.ID, ip,
		string(c.GetHeader("User-Agent")), authRuntime.IdleTTL, authRuntime.AbsoluteTTL)
	if err != nil {
		response.Biz(c, response.NewBizError(500, "create session failed"))
		return
	}
	csrf, err := newCSRFToken()
	if err != nil {
		response.Biz(c, response.NewBizError(500, "create csrf token failed"))
		return
	}
	setSessionCookies(c, token, csrf, sess.ExpiresAt)
	role, projects, _ := svc.Auth().EffectiveAccess(ctx, u.ID)
	RecordLoginAudit(c, u.Username, u.ID, "success", "")
	dto := authMeDTOFromUser(u, role, "session")
	dto.Projects = projectRoleNamesDTO(projects)
	response.Success(c, loginResponse{
		authMeDTO: dto,
		CSRFToken: csrf, ExpiresAt: sess.ExpiresAt,
	})
}

// Logout 吊销当前会话并清 Cookie。
func Logout(ctx context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.Source == "session" && p.SessionID != 0 {
		if svc := GetSyncService(); svc != nil {
			_ = svc.Auth().RevokeSession(ctx, p.SessionID, p.UserID, false)
		}
		recordAuditDetail(ctx, c, "auth.logout", "auth", "session", "退出登录", "")
	}
	clearSessionCookies(c)
	response.Success(c, nil)
}

// Me 返回当前主体与能力。
func Me(_ context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.Username == "" && p.UserID == 0 {
		response.Biz(c, response.NewBizError(401, "unauthorized"))
		return
	}
	response.Success(c, principalDTO(p))
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ChangePassword 改自己的密码；成功后吊销其他会话。
func ChangePassword(ctx context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.UserID == 0 {
		response.Biz(c, response.NewBizError(403, "local account required"))
		return
	}
	var req changePasswordRequest
	if err := c.BindJSON(&req); err != nil || req.CurrentPassword == "" || req.NewPassword == "" {
		response.Biz(c, response.NewBizError(400, "current_password and new_password are required"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	if err := svc.Auth().ChangePassword(ctx, p.UserID, req.CurrentPassword, req.NewPassword); err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			response.Biz(c, response.NewBizError(400, "current password is incorrect"))
			return
		}
		response.Biz(c, response.NewBizError(400, err.Error()))
		return
	}
	_, _ = svc.Auth().RevokeUserSessions(ctx, p.UserID, p.SessionID)
	recordAuditDetail(ctx, c, "auth.password.change", "user", p.Username, "修改密码", "")
	response.Success(c, nil)
}

type sessionDTO struct {
	ID         uint       `json:"id"`
	Current    bool       `json:"current"`
	IP         string     `json:"ip"`
	UserAgent  string     `json:"user_agent"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

func sessionDTOFrom(s *model.AuthSession, currentID uint) sessionDTO {
	return sessionDTO{
		ID: s.ID, Current: s.ID == currentID, IP: s.IP, UserAgent: s.UserAgent,
		CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt, ExpiresAt: s.ExpiresAt, RevokedAt: s.RevokedAt,
	}
}

// ListMySessions 列出自己的会话（不含 token_hash）。
func ListMySessions(ctx context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.UserID == 0 {
		response.Biz(c, response.NewBizError(403, "local account required"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	list, err := svc.Auth().ListSessions(ctx, p.UserID)
	if err != nil {
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	out := make([]sessionDTO, 0, len(list))
	for _, s := range list {
		out = append(out, sessionDTOFrom(s, p.SessionID))
	}
	response.Success(c, map[string]any{"list": out})
}

// RevokeMySession 吊销自己的指定会话。
func RevokeMySession(ctx context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.UserID == 0 {
		response.Biz(c, response.NewBizError(403, "local account required"))
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.Biz(c, response.NewBizError(400, "invalid session id"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	if err := svc.Auth().RevokeSession(ctx, uint(id), p.UserID, false); err != nil {
		if errors.Is(err, service.ErrSessionNotFound) || errors.Is(err, service.ErrSessionForbidden) {
			response.NotFound(c, "session not found")
			return
		}
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	recordAuditDetail(ctx, c, "auth.session.revoke", "session", strconv.FormatUint(id, 10), "吊销会话", "")
	response.Success(c, nil)
}
