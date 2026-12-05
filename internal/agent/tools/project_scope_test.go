package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	coremodel "github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// projectOperatorCtx 模拟「全局 readonly + 项目 2 operator」的 MCP/AI 调用方。
func projectOperatorCtx(projects map[uint]authz.Role) context.Context {
	p := authz.Principal{
		UserID: 42, Username: "proj-op", Role: authz.RoleReadonly,
		Source: "session", Projects: projects,
	}
	return WithScope(authz.WithPrincipal(context.Background(), p), &fakeScope{})
}

// TestRunTask_ProjectScope：项目 operator 只能触发自己项目的任务。
func TestRunTask_ProjectScope(t *testing.T) {
	m := toolstest.NewMock()
	m.Tasks = []*corebridge.SyncTask{
		{Key: "t-a", ProjectID: 2},
		{Key: "t-b", ProjectID: 3},
	}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	out, err := reg.ByName("run_task").InvokableRun(ctx, `{"task_key":"t-a"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required", "项目内 operator 应通过项目闸门")

	out, err = reg.ByName("run_task").InvokableRun(ctx, `{"task_key":"t-b"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "项目 3")
}

// TestRetryAndRebuild_ProjectScope：重试/重建与 run_task 同一套判定。
func TestRetryAndRebuild_ProjectScope(t *testing.T) {
	m := toolstest.NewMock()
	m.Tasks = []*corebridge.SyncTask{{Key: "t-a", ProjectID: 2}, {Key: "t-b", ProjectID: 3}}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	for _, tool := range []string{"retry_sync_run", "rebuild_task"} {
		out, err := reg.ByName(tool).InvokableRun(ctx, `{"task_key":"t-a"}`)
		require.NoError(t, err)
		assert.Contains(t, out, "confirmation_required", tool)

		out, err = reg.ByName(tool).InvokableRun(ctx, `{"task_key":"t-b"}`)
		require.NoError(t, err)
		assert.Contains(t, out, "forbidden", tool)
	}
}

// TestHistsyncTools_ProjectScope：历史同步通道/推送目标按通道项目判定。
func TestHistsyncTools_ProjectScope(t *testing.T) {
	m := toolstest.NewMock()
	m.HistoryChannels = []*corebridge.HistoryChannelDTO{
		{ID: 1, ProjectID: 2},
		{ID: 2, ProjectID: 3},
	}
	m.HistoryTargets = []*coremodel.HistoryTarget{
		{ID: 10, ChannelID: 1},
		{ID: 20, ChannelID: 2},
	}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	out, err := reg.ByName("sync_histsync_channel").InvokableRun(ctx, `{"channel_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")

	out, err = reg.ByName("sync_histsync_channel").InvokableRun(ctx, `{"channel_id":2}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")

	out, err = reg.ByName("rotate_history_target_credential").InvokableRun(ctx,
		`{"target_id":10,"cred_type":"token","credential":"x"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")

	out, err = reg.ByName("rotate_history_target_credential").InvokableRun(ctx,
		`{"target_id":20,"cred_type":"token","credential":"x"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
}

// TestDangerTool_GlobalReadonlyStillDenied：没有项目授权时全局 readonly 仍被拒。
func TestDangerTool_GlobalReadonlyStillDenied(t *testing.T) {
	m := toolstest.NewMock()
	m.Tasks = []*corebridge.SyncTask{{Key: "t", ProjectID: 2}}
	reg := NewRegistry(m)
	ctx := WithScope(authz.WithPrincipal(context.Background(), authz.Principal{
		Role: authz.RoleReadonly, Source: "session",
	}), &fakeScope{})

	out, err := reg.ByName("run_task").InvokableRun(ctx, `{"task_key":"t"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
}

// TestDangerTool_ArchivedProjectFreezesWrites：归档项目冻结写操作。
func TestDangerTool_ArchivedProjectFreezesWrites(t *testing.T) {
	m := toolstest.NewMock()
	m.Tasks = []*corebridge.SyncTask{{Key: "t", ProjectID: 2}}
	m.ArchivedProjects = map[uint]bool{2: true}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	out, err := reg.ByName("run_task").InvokableRun(ctx, `{"task_key":"t"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "归档")
}
