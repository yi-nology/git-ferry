package git_sync

import (
	"github.com/cloudwego/hertz/pkg/app"

	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// 身份上下文：内网/公网壳在鉴权中间件里写入已认证用户，
// handler 审计与后续权限判断统一从这里读取。
// core 不感知登录态，只落库 OperationLog.Actor 字符串。

const authUserKey = "auth_user"
const authPrincipalKey = "auth_principal"

// SetAuthUser 由壳层鉴权中间件调用，写入已认证用户名（SSO/网关头/自定义 IdP）。
func SetAuthUser(c appRequestContext, user string) {
	if user == "" || c == nil {
		return
	}
	c.Set(authUserKey, user)
}

// GetAuthUser 读取已认证用户名；未设置时返回空串。
func GetAuthUser(c appRequestContext) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Value(authUserKey).(string); ok {
		return v
	}
	return ""
}

// appRequestContext 最小依赖，便于测试；生产为 *app.RequestContext。
// Hertz 的 Value 参数类型是 any。
type appRequestContext interface {
	Set(key string, value any)
	Value(key any) any
}

// SetPrincipal 写入已认证主体（E1）。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func SetPrincipal(c appRequestContext, p authz.Principal) {
	if c == nil {
		return
	}
	c.Set(authPrincipalKey, p)
}

// GetPrincipal 读取已认证主体。
func GetPrincipal(c appRequestContext) (authz.Principal, bool) {
	if c == nil {
		return authz.Principal{}, false
	}
	p, ok := c.Value(authPrincipalKey).(authz.Principal)
	return p, ok
}

// PrincipalFromRequest 兼容内网自定义 Provider：没有显式 Principal 时
// 用 SetAuthUser/SetAuthRole 写入的值合成 external 主体。
func PrincipalFromRequest(c *app.RequestContext) authz.Principal {
	if p, ok := GetPrincipal(c); ok {
		return p
	}
	return authz.Principal{Username: GetAuthUser(c), Role: GetAuthRole(c), Source: "external"}
}
