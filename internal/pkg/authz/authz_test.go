package authz

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

// 权限矩阵单源:新增角色/能力时这里必须仍保持单调（admin ⊇ operator ⊇ readonly）。
func TestRoleMatrix_MonotonicCapabilities(t *testing.T) {
	assert.True(t, Can(RoleAdmin, "read"))
	assert.True(t, Can(RoleAdmin, "write"))
	assert.True(t, Can(RoleAdmin, "manage"))

	assert.True(t, Can(RoleOperator, "read"))
	assert.True(t, CanWrite(RoleOperator))
	assert.False(t, IsAdmin(RoleOperator))

	assert.True(t, Can(RoleReadonly, "read"))
	assert.False(t, CanWrite(RoleReadonly))
	assert.False(t, IsAdmin(RoleReadonly))

	assert.False(t, Can(Role("unknown"), "read"), "未知角色回落无权限")
}

func TestRoleMatrix_SnapshotDeterministic(t *testing.T) {
	first := MatrixSnapshot()
	assert.NotEmpty(t, first)
	assert.Equal(t, first, MatrixSnapshot(), "同一矩阵的快照必须稳定（审计/诊断可比对）")
}

// TestRoleFromContextOk 显式存在性:与 RoleFromContext 的缺省回落区分开 ——
// 集群审批闸靠它决定「要不要回读会话授权面」,分不清就会把 worker 侧
// 没带角色的请求误当 readonly(实测踩过:admin 会话在 worker 全被拒)。
func TestRoleFromContextOk(t *testing.T) {
	r, ok := RoleFromContextOk(context.Background())
	assert.False(t, ok, "没带角色必须可辨识")
	assert.Equal(t, RoleReadonly, r, "缺省仍是安全侧回落")

	r, ok = RoleFromContextOk(WithRole(context.Background(), RoleAdmin))
	assert.True(t, ok)
	assert.Equal(t, RoleAdmin, r)

	// 显式 readonly 与「没带」必须可区分:前者绝不能被授权面抬权。
	r, ok = RoleFromContextOk(WithRole(context.Background(), RoleReadonly))
	assert.True(t, ok)
	assert.Equal(t, RoleReadonly, r)
}

// TestPrincipalRoundTrip E1：Principal 在 ctx 中可往返，Actor/能力判定正确。
func TestPrincipalRoundTrip(t *testing.T) {
	p := Principal{
		UserID: 7, Username: "alice", DisplayName: "Alice",
		Role: RoleOperator, Source: "session", SessionID: 9, MustChange: true,
	}
	got, ok := PrincipalFromContext(WithPrincipal(context.Background(), p))
	if !ok || got != p {
		t.Fatalf("round trip mismatch: %#v %v", got, ok)
	}
	if p.Actor() != "Alice@alice" {
		t.Fatalf("actor: %s", p.Actor())
	}
	if !p.CanWrite() || p.IsAdmin() {
		t.Fatal("operator must write but not admin")
	}
}
