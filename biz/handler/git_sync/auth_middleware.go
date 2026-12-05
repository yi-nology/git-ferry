package git_sync

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oagentkit/guardx/logredact"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

func keyFingerprint(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])[:8]
}

// NoStore 认证响应禁止缓存（登录态/用户资料不进共享缓存）。
func NoStore(ctx context.Context, c *app.RequestContext) {
	c.Response.Header.Set("Cache-Control", "no-store")
	c.Next(ctx)
}

// attachAccess 加载项目级角色（E2）。
//
// overrideGlobal=true 时用 EffectiveAccess 的聚合全局角色覆盖认证器给的
// 角色（会话/OIDC/DB Key 都以本地绑定为准）；env_key 的显式配置角色保留。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func attachAccess(ctx context.Context, p authz.Principal, overrideGlobal bool) (authz.Principal, bool) {
	if p.UserID == 0 {
		return p, true
	}
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	global, projects, err := svc.Auth().EffectiveAccess(ctx, p.UserID)
	if err != nil {
		return authz.Principal{}, false
	}
	if overrideGlobal {
		p.Role = ParseRole(global)
	}
	if len(projects) > 0 {
		p.Projects = make(map[uint]authz.Role, len(projects))
		for id, r := range projects {
			p.Projects[id] = ParseRole(r)
		}
	}
	return p, true
}

// AuthenticateSession 用 gf_session Cookie 校验服务端会话。
func AuthenticateSession(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	token := string(c.Cookie(authRuntime.SessionCookie))
	if token == "" {
		return authz.Principal{}, false
	}
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, role, sess, err := svc.Auth().ValidateSession(ctx, token, authRuntime.IdleTTL, authRuntime.AbsoluteTTL)
	if err != nil {
		return authz.Principal{}, false
	}
	return attachAccess(ctx, authz.Principal{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
		Role: ParseRole(role), Source: "session", SessionID: sess.ID,
		MustChange: u.MustChangePassword,
	}, true)
}

// AuthenticateAPIKey 先认环境变量/进程内 Key（兼容），再认 DB Key。
func AuthenticateAPIKey(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	key := string(c.GetHeader("X-API-Key"))
	if key == "" {
		return authz.Principal{}, false
	}
	if role, ok := ResolveAPIKeyRole(key); ok {
		// 主共享 Key：映射到 bootstrap 管理员；scoped key：无用户行。
		if GetAPIKey() != "" && subtle.ConstantTimeCompare([]byte(key), []byte(GetAPIKey())) == 1 {
			svc := GetSyncService()
			if svc == nil {
				return authz.Principal{}, false
			}
			// bootstrap 用户存在时映射其身份；不存在（旧部署/测试）保留共享 Key 语义。
			u, err := svc.Auth().FindBootstrapUser(ctx)
			if err == nil {
				if u.Status != model.UserStatusActive {
					return authz.Principal{}, false
				}
				return attachAccess(ctx, authz.Principal{
					UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
					Role: ParseRole(string(role)), Source: "env_key",
				}, false)
			}
			return authz.Principal{
				Username: "api-key:" + keyFingerprint(key),
				Role:     ParseRole(string(role)), Source: "env_key",
			}, true
		}
		return authz.Principal{Username: "api-key:" + keyFingerprint(key), Role: role, Source: "api_key"}, true
	}
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, role, _, err := svc.Auth().VerifyAPIKey(ctx, key)
	if err != nil {
		return authz.Principal{}, false
	}
	return attachAccess(ctx, authz.Principal{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
		Role: ParseRole(role), Source: "api_key",
	}, true)
}

// AuthenticateOIDC 校验 Bearer JWT，按 (issuer|sub) JIT 建/查用户，
// 角色以本地绑定为准（首次绑定 seed 来自 role_claim/default_role）。
func AuthenticateOIDC(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	claims, cfg, ok := resolveOIDCClaims(c)
	if !ok {
		return authz.Principal{}, false
	}
	userClaim := cfg.UserClaim
	if userClaim == "" {
		userClaim = "sub"
	}
	roleClaim := cfg.RoleClaim
	if roleClaim == "" {
		roleClaim = "role"
	}
	username := stringClaim(claims.Extra, userClaim)
	if username == "" {
		username = claims.Sub
	}
	role := stringClaim(claims.Extra, roleClaim)
	if role == "" {
		role = cfg.DefaultRole
	}
	email := stringClaim(claims.Extra, "email")
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, err := svc.Auth().EnsureExternalUser(ctx, model.UserSourceOIDC, cfg.Issuer, claims.Sub, username, email, role)
	if err != nil || u.Status != model.UserStatusActive {
		return authz.Principal{}, false
	}
	return attachAccess(ctx, authz.Principal{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
		Role: ParseRole(role), Source: "oidc",
	}, true)
}

// EnforceCSRF 双提交校验（仅会话来源调用）；失败已写 403 与审计。
func EnforceCSRF(c *app.RequestContext) bool {
	switch string(c.Method()) {
	case "GET", "HEAD", "OPTIONS":
		return true
	}
	cookie := string(c.Cookie(authRuntime.CSRFCookie))
	header := string(c.GetHeader("X-CSRF-Token"))
	if cookie != "" && header != "" &&
		subtle.ConstantTimeCompare([]byte(cookie), []byte(header)) == 1 {
		return true
	}
	RecordSecurityEvent(c, "auth.csrf_denied", "auth", "csrf", "missing or mismatched token")
	response.Biz(c, response.NewBizError(403, "csrf token invalid"))
	c.Abort()
	return false
}

// BlockMustChange 强制改密：会话来源只放行自查端点。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func BlockMustChange(c *app.RequestContext, p authz.Principal) bool {
	if !p.MustChange || p.Source != "session" {
		return false
	}
	path := string(c.Path())
	method := string(c.Method())
	allowed := path == "/api/v1/auth/me" ||
		path == "/api/v1/auth/password" ||
		path == "/api/v1/auth/logout" ||
		(path == "/api/v1/auth/sessions" && method == "GET")
	if allowed {
		return false
	}
	response.Biz(c, response.NewBizError(403, "password_change_required"))
	c.Abort()
	return true
}

// RecordSecurityEvent 记录安全事件（中间件层），失败不阻塞主流程。
func RecordSecurityEvent(c *app.RequestContext, action, resourceType, resourceKey, detail string) {
	p := PrincipalFromRequest(c)
	entry := &corebridge.OperationLog{
		Action: action, ResourceType: resourceType, ResourceKey: resourceKey, Resource: action,
		Actor: p.Actor(), ActorUserID: p.UserID, ActorSource: p.Source,
		IP: c.ClientIP(), Status: "failed", Detail: logredact.Redact(detail),
		RequestID: string(c.Response.Header.Get("X-Request-ID")),
	}
	if svc := GetSyncService(); svc != nil {
		_ = svc.RecordOperation(context.Background(), entry)
	}
}

// RecordLoginAudit 登录成功/失败审计（此时还没有 Principal）。
func RecordLoginAudit(c *app.RequestContext, username string, userID uint, status, detail string) {
	entry := &corebridge.OperationLog{
		Action: "auth.login", ResourceType: "user", ResourceKey: username,
		Resource: "登录 " + username, Actor: username, ActorUserID: userID,
		ActorSource: "local", IP: c.ClientIP(), Status: status,
		Detail: logredact.Redact(detail), RequestID: string(c.Response.Header.Get("X-Request-ID")),
	}
	if svc := GetSyncService(); svc != nil {
		_ = svc.RecordOperation(context.Background(), entry)
	}
}
