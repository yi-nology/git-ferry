package git_sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
	handler "github.com/yi-nology/git-ferry/biz/handler/git_sync"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// AuthMiddlewareProvider 允许壳层（公网 / 内网）替换默认 X-API-Key 鉴权，
// 例如内网 SSO、反向代理注入用户头、CAS/OIDC。返回 nil 时回退默认实现。
type AuthMiddlewareProvider func() app.HandlerFunc

var authProvider AuthMiddlewareProvider

// SetAuthMiddlewareProvider 注册自定义鉴权。须在路由注册（Register）之前调用。
func SetAuthMiddlewareProvider(p AuthMiddlewareProvider) {
	authProvider = p
}

// ResolveAuthMiddleware 认证链：自定义 Provider 优先独占；
// 否则 会话 Cookie → OIDC Bearer → API Key（环境变量/DB）。
func ResolveAuthMiddleware() app.HandlerFunc {
	if authProvider != nil {
		if mw := authProvider(); mw != nil {
			return mw
		}
	}
	return func(ctx context.Context, c *app.RequestContext) {
		p, ok := handler.AuthenticateSession(ctx, c)
		fromSession := ok
		if !ok {
			if p, ok = handler.AuthenticateOIDC(ctx, c); !ok {
				p, ok = handler.AuthenticateAPIKey(ctx, c)
			}
		}
		if !ok {
			c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			c.Abort()
			return
		}
		if fromSession {
			if !handler.EnforceCSRF(c) {
				return
			}
			if handler.BlockMustChange(c, p) {
				return
			}
		}
		handler.SetPrincipal(c, p)
		handler.SetAuthUser(c, p.Actor())
		handler.SetAuthRole(c, p.Role)
		c.Next(authz.WithPrincipal(ctx, p))
	}
}

// DefaultAPIKeyAuthMiddleware 校验 X-API-Key（常量时间比较）。
// API Key 由壳层注入（handler.SetAPIKey），不经过 git-ferry-core。
// 服务端 API Key 为空时拒绝全部请求。
// 角色:主 key 用环境变量 GIT_SYNC_API_KEY_ROLE 指定(默认 admin,兼容旧行为);
// 附加的带角色 key 走 handler.SetScopedAPIKey 注册(外部 agent 用只读 key)。
func DefaultAPIKeyAuthMiddleware() app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		if handler.GetAPIKey() == "" && handler.ScopedAPIKeyCount() == 0 {
			c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized: API key not configured"})
			c.Abort()
			return
		}
		apiKey := string(c.GetHeader("X-API-Key"))
		role, ok := handler.ResolveAPIKeyRole(apiKey)
		if !ok {
			c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			c.Abort()
			return
		}
		// 写入不可伪造的审计身份:共享 API Key 场景下客户端 X-User 可信度为零,
		// 若不在此覆盖,任何持 key 的调用方都能冒充任意操作人。
		// 指纹取**实际使用的 key** ⇒ 不同 key 在审计里可区分(外部 agent 的只读 key 单独可辨)。
		handler.SetAuthUser(c, "api-key:"+keyFingerprint(apiKey))
		handler.SetAuthRole(c, role)
		// 角色**跟着 ctx 往后走**:工具层要判角色,
		// 而进程内直调 core service 的入口(MCP / AI 助手)不过路由守卫。
		c.Next(authz.WithRole(ctx, role))
	}
}

// keyFingerprint 取 API Key 指纹(非密钥本体),作审计 actor 标识。
// 不写入完整 key,避免日志泄密;同 key 在不同环境可区分。
func keyFingerprint(key string) string {
	if key == "" {
		return "empty"
	}
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])[:8]
}
