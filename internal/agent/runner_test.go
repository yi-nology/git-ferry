package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"

	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

func newTestRunner(t *testing.T, m *toolstest.Mock, steps ...toolstest.FakeStep) *Runner {
	t.Helper()
	fm := toolstest.NewFakeModel()
	for _, s := range steps {
		fm.Append(s)
	}
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, tools.NewRegistry(m))
	require.NoError(t, err)
	return NewRunner(eng, 2)
}

// drainEvents 收完事件流,返回累计文本与事件列表。
func drainEvents(t *testing.T, ch <-chan Event) (string, []Event) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	var (
		text   string
		events []Event
	)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return text, events
			}
			events = append(events, ev)
			if ev.Type == "delta" {
				text += ev.Content
			}
			if ev.Type == "error" {
				t.Fatalf("runner 出错: %s", ev.Content)
			}
		case <-deadline:
			t.Fatal("等待事件超时")
		}
	}
}

// drainEventsTolerant 收完事件流但容忍 error 事件(取消场景的收敛测试用)。
func drainEventsTolerant(t *testing.T, ch <-chan Event) []Event {
	t.Helper()
	deadline := time.After(10 * time.Second)
	var events []Event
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

func TestRunner_TextReply(t *testing.T) {
	r := newTestRunner(t, toolstest.NewMock(), toolstest.FakeStep{Content: "你好,我是同步助手"})
	st := NewSessionStore(time.Minute, 20)
	sess := st.Create()

	ch, cancel, err := r.Run(authz.WithRole(context.Background(), authz.RoleAdmin), sess, "你是谁")
	require.NoError(t, err)
	defer cancel()
	text, events := drainEvents(t, ch)

	assert.Equal(t, "你好,我是同步助手", text)
	assert.Equal(t, "start", events[0].Type)
	assert.Equal(t, sess.ID, events[0].SessionID)
	assert.Equal(t, "done", events[len(events)-1].Type)
	assert.Len(t, sess.Messages, 2, "会话应存 user+assistant 两条")
	assert.Equal(t, "你好,我是同步助手", sess.Messages[1].Content)
}

func TestRunner_CancelStopsAndReleasesSemaphore(t *testing.T) {
	fm := toolstest.NewFakeModel()
	hold := make(chan struct{})
	fm.Hold = hold
	fm.Append(toolstest.FakeStep{Content: "long"})
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, tools.NewRegistry(toolstest.NewMock()))
	require.NoError(t, err)
	r := NewRunner(eng, 1)
	st := NewSessionStore(time.Minute, 20)

	ch, cancel, err := r.Run(context.Background(), st.Create(), "a")
	require.NoError(t, err)
	time.Sleep(80 * time.Millisecond) // 进入模型调用
	cancel()                          // 消费方消失
	drainEventsTolerant(t, ch)        // goroutine 应收敛、chan 关闭
	close(hold)

	// 信号量必须已释放:再次 Run 可成功且正常完成
	ch2, cancel2, err := r.Run(context.Background(), st.Create(), "b")
	require.NoError(t, err, "取消后信号量应已释放")
	text2, events2 := drainEvents(t, ch2)
	assert.Equal(t, "long", text2)
	assert.Equal(t, "done", events2[len(events2)-1].Type)
	cancel2()
}

func TestRunner_ToolLoop_WithConfirm(t *testing.T) {
	m := toolstest.NewMock()
	r := newTestRunner(t, m,
		toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`},
		toolstest.FakeStep{Content: "已发送确认请求,请在确认后执行"},
	)
	st := NewSessionStore(time.Minute, 20)
	sess := st.Create()

	ch, cancel, err := r.Run(authz.WithRole(context.Background(), authz.RoleAdmin), sess, "帮我同步 t1")
	require.NoError(t, err)
	defer cancel()
	_, events := drainEvents(t, ch)

	var confirm *Event
	for i := range events {
		if events[i].Type == "tool_confirm" {
			confirm = &events[i]
		}
	}
	require.NotNil(t, confirm, "应有 tool_confirm 事件")
	assert.Equal(t, "run_task", confirm.Tool)
	assert.NotEmpty(t, confirm.Token)
	assert.Empty(t, m.RunTaskKey(), "未确认不执行")

	// 批准续跑(审批闸形态):标准施加面执行,事件流同 Run 词表。
	ch2, cancel2, err := r.ApproveCall(authz.WithRole(context.Background(), authz.RoleAdmin), sess, confirm.Token)
	require.NoError(t, err)
	_, approveEvents := drainEvents(t, ch2)
	cancel2()
	var executed bool
	for _, ev := range approveEvents {
		if ev.Type == "tool_end" && ev.Tool == "run_task" && strings.Contains(ev.Result, `"status":"accepted"`) {
			executed = true
		}
		if ev.Type == "error" {
			t.Fatalf("批准续跑不应报错: %s", ev.Content)
		}
	}
	assert.True(t, executed, "确认后应真实执行")
	assert.Equal(t, "t1", m.RunTaskKey())

	// callID 一次性:同一挂起调用再次批准 → loop 判「不在挂起状态」→ error 事件。
	ch3, cancel3, err := r.ApproveCall(authz.WithRole(context.Background(), authz.RoleAdmin), sess, confirm.Token)
	require.NoError(t, err)
	events3 := drainEventsTolerant(t, ch3)
	cancel3()
	assert.NotEmpty(t, events3)
	assert.Equal(t, "error", events3[len(events3)-1].Type, "重复批准应报错")
}

func TestRunner_Busy(t *testing.T) {
	fm := toolstest.NewFakeModel()
	hold := make(chan struct{})
	fm.Hold = hold
	fm.Append(toolstest.FakeStep{Content: "long"})
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, tools.NewRegistry(toolstest.NewMock()))
	require.NoError(t, err)
	r := NewRunner(eng, 1)
	st := NewSessionStore(time.Minute, 20)

	ch1, cancel1, err := r.Run(context.Background(), st.Create(), "a")
	require.NoError(t, err)
	defer cancel1()
	time.Sleep(100 * time.Millisecond) // 等 goroutine 进入模型调用并占住信号量

	_, _, err = r.Run(context.Background(), st.Create(), "b")
	assert.ErrorIs(t, err, ErrBusy)

	close(hold) // 放行
	drainEvents(t, ch1)
}

func TestRunner_SessionStoreAttached(t *testing.T) {
	r := newTestRunner(t, toolstest.NewMock(), toolstest.FakeStep{Content: "ok"})
	st := r.Sessions()
	require.NotNil(t, st)
	sess := st.Create()
	// Session 适配 tools.SessionScope:经 Session 代理到 store
	_, err := sess.SetPending("run_task", `{}`)
	require.NoError(t, err)
	assert.NotNil(t, sess.PendingSnapshot())
}
