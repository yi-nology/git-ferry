package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/agent/engine/delegate"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// fakeDelegator 记录被委派的任务(委派链路测试用)。
type fakeDelegator struct {
	calledCh chan struct{}
	got      delegate.Request
	out      string
}

func (f *fakeDelegator) Delegate(_ context.Context, req delegate.Request) (string, error) {
	f.got = req
	select {
	case f.calledCh <- struct{}{}:
	default:
	}
	return f.out, nil
}

// Test委派链路端到端 内置助手(eino + 假模型)→ **真实的** delegate 工具 →
// 委派执行器。走完「模型发起 → 危险工具要确认 → 确认后真的派出去」全链路。
func Test委派链路端到端(t *testing.T) {
	d := &fakeDelegator{calledCh: make(chan struct{}, 1), out: "外部 agent 干完了:改了 2 个文件"}
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "ai_code_delegate", ToolArgs: `{"prompt":"修个登录 bug"}`})
	fm.Append(toolstest.FakeStep{Content: "已委托外部 agent"})

	reg := tools.NewRegistry(toolstest.NewMock())
	reg.SetDelegator(d)
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, reg)
	require.NoError(t, err)
	r := NewRunner(eng, 2)
	sess := r.Sessions().Create()

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	ch, cancel, err := r.Run(ctx, sess, "帮我改个登录 bug")
	require.NoError(t, err)
	defer cancel()

	// 第一轮:delegate 是危险工具 ⇒ 必须先要确认,不能直接派出去
	events := drainAll(t, ch)
	var confirm *Event
	for i := range events {
		if events[i].Type == "tool_confirm" && events[i].Tool == "ai_code_delegate" {
			confirm = &events[i]
		}
	}
	require.NotNil(t, confirm, "委派外部 agent 必须走确认链路")
	select {
	case <-d.calledCh:
		t.Fatal("未确认前不得真的派出去")
	default:
	}

	// 批准续跑:账本 approved→executing→outcome,委派**异步派发**;
	// 续跑事件流与 Run 同词表(drainAll 收到 done 收口)。
	ch2, cancel2, err := r.ApproveCall(ctx, sess, confirm.Token)
	require.NoError(t, err)
	defer cancel2()
	approveEvents := drainAll(t, ch2)
	var dispatched bool
	for _, ev := range approveEvents {
		if ev.Type == "tool_end" && strings.Contains(ev.Result, `"status":"dispatched"`) {
			dispatched = true
		}
		if ev.Type == "error" {
			t.Fatalf("批准续跑不应报错: %s", ev.Content)
		}
	}
	assert.True(t, dispatched, "批准后委派应异步派发(dispatched)")

	// 等委派真正被发起
	select {
	case <-d.calledCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待委派发起超时")
	}
	assert.Equal(t, "修个登录 bug", d.got.Prompt, "prompt 要原样传给委派执行器")
}

// Test委派链路_参数覆盖 允许单次委派覆盖 agent 名与工作目录。
func Test委派链路_参数覆盖(t *testing.T) {
	d := &fakeDelegator{calledCh: make(chan struct{}, 1), out: "ok"}
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "ai_code_delegate",
		ToolArgs: `{"prompt":"p","agent":"codex","cwd":"/tmp/ws"}`})
	reg := tools.NewRegistry(toolstest.NewMock())
	reg.SetDelegator(d)
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, reg)
	require.NoError(t, err)
	r := NewRunner(eng, 2)
	sess := r.Sessions().Create()

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	ch, cancel, err := r.Run(ctx, sess, "干活")
	require.NoError(t, err)
	defer cancel()
	events := drainAll(t, ch)
	var confirm *Event
	for i := range events {
		if events[i].Type == "tool_confirm" {
			confirm = &events[i]
		}
	}
	require.NotNil(t, confirm)
	ch2, cancel2, err := r.ApproveCall(ctx, sess, confirm.Token)
	require.NoError(t, err)
	defer cancel2()
	drainAll(t, ch2)
	// 异步派发 ⇒ 等它真的被发起再断言参数
	select {
	case <-d.calledCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待委派发起超时")
	}
	assert.Equal(t, "codex", d.got.Agent, "agent 覆盖要传下去")
	assert.Equal(t, "/tmp/ws", d.got.Cwd, "工作目录覆盖要传下去")
}

// Test委派链路_未装配执行器时如实报错 未装配时工具应返回说明,而不是静默成功。
func Test委派链路_未装配执行器时如实报错(t *testing.T) {
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "ai_code_delegate", ToolArgs: `{"prompt":"x"}`})
	reg := tools.NewRegistry(toolstest.NewMock())
	// **不** SetDelegator
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, reg)
	require.NoError(t, err)
	r := NewRunner(eng, 2)
	sess := r.Sessions().Create()

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	ch, cancel, err := r.Run(ctx, sess, "干活")
	require.NoError(t, err)
	defer cancel()
	events := drainAll(t, ch)
	var confirm *Event
	for i := range events {
		if events[i].Type == "tool_confirm" {
			confirm = &events[i]
		}
	}
	require.NotNil(t, confirm)
	ch2, cancel2, err := r.ApproveCall(ctx, sess, confirm.Token)
	require.NoError(t, err)
	defer cancel2()
	evs2 := drainAll(t, ch2)
	var saidUnavailable bool
	for _, ev := range evs2 {
		if ev.Type == "tool_end" && strings.Contains(ev.Result, "未配置") {
			saidUnavailable = true
		}
	}
	assert.True(t, saidUnavailable, "未装配执行器时要如实说明(观察回喂)")
}

// drainAll 收完一轮事件。
func drainAll(t *testing.T, ch <-chan Event) []Event {
	t.Helper()
	var events []Event
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return events
			}
			events = append(events, ev)
		case <-deadline:
			t.Fatal("等待事件超时")
		}
	}
}
