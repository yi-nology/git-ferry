package agent

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/goagent-kernel/checkpoint"

	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// mustClusterPG 返回测试库 DSN;未配置则显式 skip(集成测试不硬依赖 PG)。
// 本地起库示例:
//
//	docker run -d --name gitferry-pg-test -e POSTGRES_PASSWORD=test \
//	  -e POSTGRES_DB=gitferry_test -p 55432:5432 postgres:16-alpine
//	GIT_FERRY_TEST_PG_DSN='postgres://postgres:test@127.0.0.1:55432/gitferry_test?sslmode=disable' \
//	  go test ./internal/agent/ -run TestClusterEnginePG -count=1
func mustClusterPG(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("GIT_FERRY_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("未设置 GIT_FERRY_TEST_PG_DSN,跳过 cluster PG 集成测试")
	}
	return dsn
}

// newClusterRunner 装配 cluster 引擎 + Runner(不自动关:调用方按生命周期关,
// 双 Close 场景由 cluster.CloseGraceful 的 CAS 兜底,但池关闭要避免二次)。
func newClusterRunner(t *testing.T, dsn string, mock *toolstest.Mock, fm *toolstest.FakeModel) *Runner {
	t.Helper()
	eng, err := NewGoagentClusterEngineWithModel(
		&Config{Model: "cluster-test"}, &captureModel{FakeModel: fm}, tools.NewRegistry(mock), dsn)
	require.NoError(t, err)
	return NewRunner(eng, 4)
}

// runClusterCtx 跑一轮并收干事件流(error 事件由 drainEvents 直接判死)。
func runClusterCtx(t *testing.T, r *Runner, ctx context.Context, sess *Session, msg string) []Event {
	t.Helper()
	ch, cancel, err := r.Run(ctx, sess, msg)
	require.NoError(t, err)
	defer cancel()
	_, evs := drainEvents(t, ch)
	return evs
}

// findEvent 取第一个指定类型的事件。
func findEvent(evs []Event, typ string) (Event, bool) {
	for i := range evs {
		if evs[i].Type == typ {
			return evs[i], true
		}
	}
	return Event{}, false
}

// findToolEvent 取指定类型且带指定工具名的事件。
func findToolEvent(evs []Event, typ, tool string) (Event, bool) {
	for i := range evs {
		if evs[i].Type == typ && evs[i].Tool == tool {
			return evs[i], true
		}
	}
	return Event{}, false
}

// TestClusterEnginePG_BasicAndTool 基本轮次 + 工具轮次:结果事件驱动的
// delta/done 映射,以及 tool_start/tool_end 卡片(参数/结果从事件面来)。
func TestClusterEnginePG_BasicAndTool(t *testing.T) {
	dsn := mustClusterPG(t)
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{Content: "集群一切正常"})
	fm.Append(toolstest.FakeStep{ToolName: "list_repos", ToolArgs: `{}`})
	fm.Append(toolstest.FakeStep{Content: "查到 1 个仓库"})
	r := newClusterRunner(t, dsn, mock, fm)
	defer func() { _ = r.Close() }()

	sess := r.Sessions().Create()
	evs := runClusterCtx(t, r, context.Background(), sess, "第一问")
	if _, ok := findEvent(evs, engine.EventStart); !ok {
		t.Fatalf("应有 start 事件,实得 %+v", evs)
	}
	var text string
	for i := range evs {
		if evs[i].Type == engine.EventDelta {
			text += evs[i].Content
		}
	}
	require.Equal(t, "集群一切正常", text)
	if _, ok := findEvent(evs, engine.EventDone); !ok {
		t.Fatalf("应有 done 事件,实得 %+v", evs)
	}

	evs = runClusterCtx(t, r, context.Background(), sess, "查仓库")
	if _, ok := findToolEvent(evs, engine.EventToolStart, "list_repos"); !ok {
		t.Fatalf("应有 list_repos 的 tool_start,实得 %+v", evs)
	}
	te, ok := findToolEvent(evs, engine.EventToolEnd, "list_repos")
	if !ok {
		t.Fatalf("应有 list_repos 的 tool_end,实得 %+v", evs)
	}
	if te.Result == "" {
		t.Fatal("tool_end 应携带工具结果")
	}
	text = ""
	for i := range evs {
		if evs[i].Type == engine.EventDelta {
			text += evs[i].Content
		}
	}
	assert.Contains(t, text, "查到 1 个仓库")
}

// TestClusterEnginePG_RebuildAfterRestart 跨「进程重启」(关引擎再开,同 DSN):
// 同一 session_id 不 404,历史从 PG 检查点投影回来,下一轮模型看到既有历史。
func TestClusterEnginePG_RebuildAfterRestart(t *testing.T) {
	dsn := mustClusterPG(t)
	mock := toolstest.NewMock()
	fm1 := toolstest.NewFakeModel()
	fm1.Append(toolstest.FakeStep{Content: "第一轮答案"})
	r1 := newClusterRunner(t, dsn, mock, fm1)
	sess := r1.Sessions().Create()
	evs := runClusterCtx(t, r1, context.Background(), sess, "第一问")
	require.NotEmpty(t, evs)
	require.NoError(t, r1.Close()) // 模拟进程退出(不注册 Cleanup,防双关池)

	fm2 := toolstest.NewFakeModel()
	fm2.Append(toolstest.FakeStep{Content: "第二轮答案"})
	r2 := newClusterRunner(t, dsn, mock, fm2)
	defer func() { _ = r2.Close() }()

	sess2, err := r2.Sessions().Get(sess.ID)
	require.NoError(t, err, "重启后同 session_id 不应 404")
	var lines []string
	for _, m := range sess2.Messages {
		lines = append(lines, m.Role+":"+m.Content)
	}
	assert.Contains(t, lines, "user:第一问")
	assert.Contains(t, lines, "assistant:第一轮答案")

	evs = runClusterCtx(t, r2, context.Background(), sess2, "第二问")
	var text string
	for _, ev := range evs {
		if ev.Type == engine.EventDelta {
			text += ev.Content
		}
	}
	assert.Equal(t, "第二轮答案", text)
}

// TestClusterEnginePG_SuspendApprovePark 危险工具挂起 → 挂起期消息暂存 →
// 批准续跑(标准施加面过 PG 闸)→ 暂存投递。角色=admin(闸 suspend)。
func TestClusterEnginePG_SuspendApprovePark(t *testing.T) {
	dsn := mustClusterPG(t)
	mock := toolstest.NewMock()
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"pk-pg"}`})
	fm.Append(toolstest.FakeStep{Content: "任务已批准执行"})
	fm.Append(toolstest.FakeStep{Content: "暂存消息已处理"})
	r := newClusterRunner(t, dsn, mock, fm)
	defer func() { _ = r.Close() }()

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	sess := r.Sessions().Create()

	// 1) 危险工具 → 闸 suspend → tool_confirm(Token=callID)。
	evs := runClusterCtx(t, r, ctx, sess, "跑任务")
	confirm, ok := findEvent(evs, engine.EventToolConfirm)
	require.True(t, ok, "应有 tool_confirm,实得 %+v", evs)
	require.NotEmpty(t, confirm.Token)
	assert.Equal(t, "run_task", confirm.Tool)
	assert.Empty(t, mock.RunTaskKey(), "挂起态工具不得执行")

	// 2) 挂起期发消息 → 暂存 + 短路重发确认卡(模型不再被调)。
	evs = runClusterCtx(t, r, ctx, sess, "记得处理暂存")
	_, ok = findEvent(evs, engine.EventToolConfirm)
	require.True(t, ok, "短路重发应再出 tool_confirm,实得 %+v", evs)
	assert.Empty(t, mock.RunTaskKey())

	// 3) 批准:本副本 loop.Approve → 标施加面执行 → 续跑 → 暂存投递。
	ch, cancel, err := r.ApproveCall(ctx, sess, confirm.Token)
	require.NoError(t, err)
	defer cancel()
	_, aevs := drainEvents(t, ch)

	assert.Equal(t, "pk-pg", mock.RunTaskKey(), "批准后工具应经闸执行")
	var text string
	for _, ev := range aevs {
		if ev.Type == engine.EventDelta {
			text += ev.Content
		}
	}
	assert.Contains(t, text, "任务已批准执行", "批准后续跑的终答")
	assert.Contains(t, text, "暂存消息已处理", "挂起期暂存消息应被投递")
}

// TestClusterEnginePG_DangerDeniedWithoutRole 无角色 ⇒ 闸 deny:
// 观察回喂模型改道,不弹确认卡、不执行。
func TestClusterEnginePG_DangerDeniedWithoutRole(t *testing.T) {
	dsn := mustClusterPG(t)
	mock := toolstest.NewMock()
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"pk-deny"}`})
	fm.Append(toolstest.FakeStep{Content: "没有权限,改用其他方式"})
	r := newClusterRunner(t, dsn, mock, fm)
	defer func() { _ = r.Close() }()

	sess := r.Sessions().Create()
	// 无角色 ctx(写权限不可证 ⇒ 拒绝)。
	evs := runClusterCtx(t, r, context.Background(), sess, "跑任务")

	_, ok := findEvent(evs, engine.EventToolConfirm)
	assert.False(t, ok, "deny 不应弹确认卡,实得 %+v", evs)
	assert.Empty(t, mock.RunTaskKey(), "deny 后工具不得执行")
	var text string
	for _, ev := range evs {
		if ev.Type == engine.EventDelta {
			text += ev.Content
		}
	}
	assert.Contains(t, text, "没有权限", "拒绝观察应回喂模型并改道")
}

// TestPendingFromSnapshot 挂起调用定位(纯函数,不依赖 PG):
// 从快照历史找「assistant 请求了工具但无结果」的第一个调用。
func TestPendingFromSnapshot(t *testing.T) {
	// 空历史:找不到。
	_, _, ok := pendingFromSnapshot(&checkpoint.Snapshot{})
	assert.False(t, ok)

	hist := `[{"Role":"system","Content":"sys"},
		{"Role":"user","Content":"跑任务"},
		{"Role":"assistant","Content":"","ToolCalls":[{"ID":"c9","Name":"run_task","Arguments":"{\"task_key\":\"k1\"}"}]}]`
	call, id, ok := pendingFromSnapshot(&checkpoint.Snapshot{Fields: map[string]string{"history": hist}})
	require.True(t, ok, "未答复的工具调用应被定位")
	assert.Equal(t, "c9", id)
	assert.Equal(t, "run_task", call.Name)
	assert.Equal(t, `{"task_key":"k1"}`, call.Arguments)

	// 该调用已有 tool 结果 ⇒ 不再是挂起调用。
	histAnswered := hist + `,{"Role":"tool","Content":"ok","ToolCallID":"c9"}`
	_, _, ok = pendingFromSnapshot(&checkpoint.Snapshot{Fields: map[string]string{"history": histAnswered}})
	assert.False(t, ok, "已答复的调用不该被当成挂起")
}
