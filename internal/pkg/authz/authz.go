// Package authz 承载访问角色(RBAC 最小集)与它在 Go context 里的传递。
//
// ## 为什么要有这个包
//
// 角色原本只存在 hertz 的 RequestContext 上(`biz/handler/git_sync`)。
// 但**工具层要判角色**:MCP 端点与 AI 助手都是**进程内直调 core service**,
// 不过 HTTP 路由 —— 路由上的 WriteGuard/AdminGuard 对它们不生效。
//
// 之前写工具只是「因为 MCP 路径不注入会话 scope」才被挡住的 ——
// 那是偶然,不是设计:一旦有人注入 scope、或新增一个没套守卫的写工具,
// 天窗立刻成立。
//
// 所以角色必须能**跟着 ctx 走到工具层**。而工具包不能反向依赖
// biz/handler(会成环),于是角色类型与 ctx 存取都放在这里 ——
// 它是纯叶子包,谁都能引。
package authz

import (
	"context"

	"github.com/oagentkit/guardx/rbac"
	"github.com/oekit/pkg/ctxscope"
)

// Role 访问角色。
type Role string

const (
	// RoleAdmin 管理员:可写、可治理、可强推。
	RoleAdmin Role = "admin"
	// RoleOperator 操作员:可写、可发布,不可强推覆盖与治理。
	RoleOperator Role = "operator"
	// RoleReadonly 只读:只能看。
	RoleReadonly Role = "readonly"
)

// ParseRole 解析角色字符串;非法回落 readonly(安全侧)。
func ParseRole(s string) Role {
	switch Role(s) {
	case RoleAdmin:
		return RoleAdmin
	case RoleOperator:
		return RoleOperator
	default:
		return RoleReadonly
	}
}

// roleMatrix 权限矩阵(guardx/rbac 单源):新增角色/能力只改这里。
//
// 能力词:
//   - read  只读
//   - write 写操作(含发布)
//   - manage 治理(强推/governance/切授权档)
var roleMatrix = rbac.Matrix{
	string(RoleAdmin):    {"read", "write", "manage"},
	string(RoleOperator): {"read", "write"},
	string(RoleReadonly): {"read"},
}

// Can 判断角色是否具备某能力。
func Can(r Role, perm string) bool {
	return roleMatrix.Can(string(r), perm)
}

// CanWrite 判断角色能否执行写操作。
func CanWrite(r Role) bool {
	return Can(r, "write")
}

// IsAdmin 判断角色是否为管理员(治理能力)。
func IsAdmin(r Role) bool {
	return Can(r, "manage")
}

// MatrixSnapshot 返回权限矩阵的确定性快照(审计/诊断用)。
func MatrixSnapshot() string {
	return roleMatrix.Snapshot()
}

// roleKey 角色的作用域 key(oekit ctxscope,命名空间治理标识防跨包撞键;
// oekit/pkg#201 落地物收编)。
var roleKey = ctxscope.NewKey[Role]("git-ferry/authz.Role")

// WithRole 把角色放进 ctx。
func WithRole(ctx context.Context, r Role) context.Context {
	if ctx == nil {
		return nil
	}
	return ctxscope.With(ctx, roleKey, r)
}

// RoleFromContext 取 ctx 里的角色;**缺省 readonly(安全侧)**。
//
// 缺省安全侧意味着:任何没设角色的调用方都只能做只读的事 ——
// 新增入口忘了传角色,后果是「不能用」,而不是「什么都能干」。
func RoleFromContext(ctx context.Context) Role {
	if ctx == nil {
		return RoleReadonly
	}
	if r, ok := ctxscope.From(ctx, roleKey); ok && r != "" {
		return r
	}
	return RoleReadonly
}

// RoleFromContextOk 取 ctx 里的角色,并报告它是否**显式存在**。
//
// 与 RoleFromContext 的区别:缺省回落 readonly 是「安全侧兜底」,但有的
// 调用方(如集群审批闸)需要区分「请求真的带了 readonly」与「根本没带
// 角色」—— 后者要回读会话授权面补齐,前者绝不能被授权面抬权。
func RoleFromContextOk(ctx context.Context) (Role, bool) {
	if ctx == nil {
		return RoleReadonly, false
	}
	if r, ok := ctxscope.From(ctx, roleKey); ok && r != "" {
		return r, true
	}
	return RoleReadonly, false
}

// ===== Principal（企业化 E1） =====

// Principal 一次请求的已认证主体。
type Principal struct {
	UserID      uint
	Username    string
	DisplayName string
	Role        Role
	// Projects 项目级角色（E2）；key=项目 ID，取用户直接绑定与用户组绑定的最高值。
	Projects   map[uint]Role
	Source     string // session|oidc|api_key|env_key|external
	SessionID  uint
	MustChange bool
}

// Actor 审计展示名：显示名@用户名，缺一退化。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func (p Principal) Actor() string {
	if p.DisplayName != "" && p.Username != "" {
		return p.DisplayName + "@" + p.Username
	}
	if p.Username != "" {
		return p.Username
	}
	return ""
}

//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func (p Principal) CanWrite() bool { return p.Role == RoleAdmin || p.Role == RoleOperator }

//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func (p Principal) IsAdmin() bool { return p.Role == RoleAdmin }

// ===== 项目作用域决策（E2） =====

// Action 资源操作能力。
type Action string

const (
	ActionRead   Action = "read"
	ActionWrite  Action = "write"
	ActionManage Action = "manage"
)

// Decide 单点授权决策：全局角色优先，其次项目角色（E2）。
//
// 语义（与 docs/design/project-scope-design.md 一致）：
//   - 全局 admin/operator 的写权限覆盖所有项目（兼容存量部署）；
//   - 项目 admin/operator 只在该项目内生效；
//   - 项目 0（未归属）只认全局绑定；
//   - read 由全局 readonly 兜底 —— 任意已认证用户可读。
func Decide(global Role, projects map[uint]Role, action Action, projectID uint) bool {
	if Can(global, string(action)) {
		return true
	}
	if projectID == 0 {
		return false
	}
	r, ok := projects[projectID]
	if !ok {
		return false
	}
	return Can(r, string(action))
}

// Decide 主体对某项目资源的决策。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func (p Principal) Decide(action Action, projectID uint) bool {
	return Decide(p.Role, p.Projects, action, projectID)
}

var principalKey = ctxscope.NewKey[Principal]("git-ferry/authz.Principal")

// WithPrincipal 把主体放进 ctx（MCP/AI 工具层判权用）。
//
//nolint:gocritic // Principal 是值语义的小对象，拷贝是刻意的（避免 nil）
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	if ctx == nil {
		return nil
	}
	return ctxscope.With(ctx, principalKey, p)
}

// PrincipalFromContext 取 ctx 里的主体。
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	return ctxscope.From(ctx, principalKey)
}
