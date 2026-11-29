package agent

import (
	"context"
	"testing"
	"time"

	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// waitTrace 轮询直到轨迹报告满足断言。
//
// 事件投影的 sink 是异步的(observe.Attach 起 goroutine 转发),detach 在
// Run 收尾才 join ⇒ SSE done 到达时投影可能还差最后几条,须轮询收敛。
func waitTrace(t *testing.T, p engine.TraceProbe, sessionID string, want func(engine.TraceReport) bool, what string) engine.TraceReport {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var rep engine.TraceReport
	for {
		var ok bool
		rep, ok = p.TraceReport(sessionID)
		if ok && want(rep) {
			return rep
		}
		if time.Now().After(deadline) {
			t.Fatalf("轨迹未在期限内达到预期(%s): found=%v report=%+v", what, ok, rep)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestTraceReport 工具回合 → 八问报告:Run 数 / 最慢工具 / 无失败无挂起;
// 未知会话 found=false。
func TestTraceReport(t *testing.T) {
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "list_repos", ToolArgs: `{}`})
	fm.Append(toolstest.FakeStep{Content: "查到 1 个仓库"})
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, tools.NewRegistry(mock))
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	probe, ok := eng.(engine.TraceProbe)
	if !ok {
		t.Fatal("内置后端应实现 engine.TraceProbe")
	}

	sess := newTestSession(t, "sess-trace")
	ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "查一下"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	evs := drainAIEvents(t, ch)
	cancel()
	for _, ev := range evs {
		if ev.Type == engine.EventError {
			t.Fatalf("意外错误事件: %s", ev.Content)
		}
	}

	// 等终态投影落进 Collector(事件 sink 异步,见 waitTrace 注释)。
	rep := waitTrace(t, probe, "sess-trace", func(r engine.TraceReport) bool {
		return r.RunCount == 1 && len(r.Runs) == 1 && r.Runs[0].Status == "succeeded"
	}, "succeeded 终态")
	if !rep.Found {
		t.Fatal("执行过的会话 Found 应为 true")
	}
	if rep.Runs[0].TurnCount < 1 {
		t.Fatalf("工具回合至少 1 个 Turn,实得 %d", rep.Runs[0].TurnCount)
	}
	if rep.SlowestToolCall == nil || rep.SlowestToolCall.Tool != "list_repos" {
		t.Fatalf("最慢工具应为 list_repos,实得 %+v", rep.SlowestToolCall)
	}
	if rep.SlowestToolCall.CallID == "" {
		t.Fatal("最慢工具应带 call_id")
	}
	if len(rep.Failures) != 0 || rep.TerminalFailure != "" || rep.PausePendingCallID != "" {
		t.Fatalf("成功会话不应有失败/挂起记录: failures=%+v terminal=%q pause=%q",
			rep.Failures, rep.TerminalFailure, rep.PausePendingCallID)
	}

	// 未知会话:本进程无执行记录。
	if _, found := probe.TraceReport("sess-trace-none"); found {
		t.Fatal("未知会话应 found=false")
	}
}

// TestTraceReportPauseReason 危险工具挂起 → 八问的「暂停原因」= 挂起的调用 ID
// (与 SSE tool_confirm 的 Token 同一个)。
func TestTraceReportPauseReason(t *testing.T) {
	mock := toolstest.NewMock()
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`})
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, tools.NewRegistry(mock))
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	probe, ok := eng.(engine.TraceProbe)
	if !ok {
		t.Fatal("内置后端应实现 engine.TraceProbe")
	}

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	sess := newTestSession(t, "sess-trace-pause")
	ch, cancel, err := eng.Run(ctx, sess, engine.Input{Message: "跑一下任务"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	evs := drainAIEvents(t, ch)
	cancel()

	var token string
	for _, ev := range evs {
		if ev.Type == engine.EventToolConfirm {
			token = ev.Token
		}
		if ev.Type == engine.EventError {
			t.Fatalf("意外错误事件: %s", ev.Content)
		}
	}
	if token == "" {
		t.Fatal("挂起应发出 tool_confirm")
	}

	rep := waitTrace(t, probe, "sess-trace-pause", func(r engine.TraceReport) bool {
		return r.PausePendingCallID != ""
	}, "挂起投影")
	if rep.PausePendingCallID != token {
		t.Fatalf("暂停原因应 = 挂起调用 ID %q(与 tool_confirm Token 同源),实得 %q",
			token, rep.PausePendingCallID)
	}
}
