package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/oekit/concurrency/async"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-runtime/chat"

	"github.com/yi-nology/git-ferry/internal/agent/agentstore"
	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// captureModel 包住 eino FakeModel,顺路捕获每次模型调用收到的消息,
// 用于断言「恢复后模型看到了既有历史(含工具结果)」。
type captureModel struct {
	*toolstest.FakeModel
	mu   sync.Mutex
	seen [][]*schema.Message
}

func (c *captureModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	c.mu.Lock()
	c.seen = append(c.seen, in)
	c.mu.Unlock()
	return c.FakeModel.Generate(ctx, in, opts...)
}

func (c *captureModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	c.mu.Lock()
	c.seen = append(c.seen, in)
	c.mu.Unlock()
	sr, sw := schema.Pipe[*schema.Message](2)
	async.GoSafe(func() {
		defer sw.Close()
		msg, err := c.FakeModel.Generate(ctx, in, opts...)
		if err != nil {
			sw.Send(nil, err)
			return
		}
		sw.Send(msg, nil)
	})
	return sr, nil
}

// seenCount 模型被调用的次数。
func (c *captureModel) seenCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seen)
}

// lastSeen 最后一次调用的消息(role:content 串)。
func (c *captureModel) lastSeen() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, m := range c.seen[len(c.seen)-1] {
		sb.WriteString(string(m.Role))
		sb.WriteString(":")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	return sb.String()
}

// drainAIEvents 收事件直到 done/error(超时 5s 防挂)。
func drainAIEvents(t *testing.T, ch <-chan engine.Event) []engine.Event {
	t.Helper()
	var out []engine.Event
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
			if ev.Type == engine.EventDone || ev.Type == engine.EventError {
				return out
			}
		case <-time.After(5 * time.Second):
			t.Fatal("事件流 5s 未收尾")
			return out
		}
	}
}

// newTestSession 构造挂 store 的会话(固定 ID,供跨重启复用)。
func newTestSession(t *testing.T, id string) *Session {
	t.Helper()
	return &Session{ID: id, store: NewSessionStore(30*time.Minute, 20)}
}

// TestGoagentEngineBasicRound 基础回合:直接终答 → delta + done,
// display 历史追加 assistant。
func TestGoagentEngineBasicRound(t *testing.T) {
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{Content: "仓库一切正常"})
	reg := tools.NewRegistry(toolstest.NewMock())
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, reg)
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	sess := newTestSession(t, "sess-basic")
	ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "查一下"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	defer cancel()
	evs := drainAIEvents(t, ch)
	var (
		gotDelta bool
		gotDone  bool
	)
	for _, ev := range evs {
		switch ev.Type {
		case engine.EventDelta:
			gotDelta = ev.Content == "仓库一切正常"
		case engine.EventDone:
			gotDone = true
		case engine.EventError:
			t.Fatalf("意外错误事件: %s", ev.Content)
		}
	}
	if !gotDelta || !gotDone {
		t.Fatalf("事件不全: delta=%v done=%v", gotDelta, gotDone)
	}
}

// TestGoagentEngineToolRound 工具回合:模型先调 list_repos 再终答;
// 断言 tool_start/tool_end 事件与 tool_end 携带工具结果。
func TestGoagentEngineToolRound(t *testing.T) {
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "list_repos", ToolArgs: `{}`})
	fm.Append(toolstest.FakeStep{Content: "查到 1 个仓库"})
	reg := tools.NewRegistry(mock)
	eng, err := NewGoagentEngineWithModel(&Config{}, fm, reg)
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	sess := newTestSession(t, "sess-tool")
	ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "列一下仓库"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	defer cancel()
	evs := drainAIEvents(t, ch)
	var (
		started bool
		ended   bool
	)
	for _, ev := range evs {
		switch ev.Type {
		case engine.EventToolStart:
			started = ev.Tool == "list_repos"
		case engine.EventToolEnd:
			ended = ev.Tool == "list_repos" && strings.Contains(ev.Result, "r1")
		case engine.EventError:
			t.Fatalf("意外错误事件: %s", ev.Content)
		}
	}
	if !started || !ended {
		t.Fatalf("工具事件不全: start=%v done=%v", started, ended)
	}
}

// TestGoagentEngineResumeAfterRestart 跨重启恢复(本方案的核心增益):
// 进程「重启」(引擎关闭重建,同一 SQLite 库与会话 ID)后,
//   - 模型看到既有历史(含工具结果)——检查点快照生效;
//   - 工具不再被执行——历史里有结果,loop 不重放。
func TestGoagentEngineResumeAfterRestart(t *testing.T) {
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	db := t.TempDir() + "/sessions.db"

	// ── 第一次「进程」:调工具,落检查点,然后退出 ──
	var cm1 *captureModel
	{
		fm := toolstest.NewFakeModel()
		fm.Append(toolstest.FakeStep{ToolName: "list_repos", ToolArgs: `{}`})
		fm.Append(toolstest.FakeStep{Content: "查到 1 个仓库"})
		cm1 = &captureModel{FakeModel: fm}
		eng, err := NewGoagentEngineWithModelAt(&Config{}, cm1, tools.NewRegistry(mock), db)
		if err != nil {
			t.Fatalf("构造引擎1: %v", err)
		}
		sess := newTestSession(t, "sess-resume")
		ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "列仓库"})
		if err != nil {
			t.Fatalf("Run1: %v", err)
		}
		drainAIEvents(t, ch)
		cancel()
		if err := eng.Close(); err != nil {
			t.Fatalf("Close1: %v", err)
		}
		if cm1.seenCount() != 2 {
			t.Fatalf("Run1 模型应被调 2 次(要工具+出终答),实得 %d", cm1.seenCount())
		}
	}

	// ── 第二次「进程」:同一库、同一会话 ID,模型直接终答 ──
	var cm2 *captureModel
	{
		fm2 := toolstest.NewFakeModel()
		fm2.Append(toolstest.FakeStep{Content: "好的,仓库 r1 还在"})
		cm2 = &captureModel{FakeModel: fm2}
		eng2, err := NewGoagentEngineWithModelAt(&Config{}, cm2, tools.NewRegistry(mock), db)
		if err != nil {
			t.Fatalf("构造引擎2: %v", err)
		}
		defer func() { _ = eng2.Close() }()
		sess := newTestSession(t, "sess-resume")
		ch, cancel, err := eng2.Run(context.Background(), sess, engine.Input{Message: "那任务呢"})
		if err != nil {
			t.Fatalf("Run2: %v", err)
		}
		evs := drainAIEvents(t, ch)
		cancel()
		for _, ev := range evs {
			if ev.Type == engine.EventToolStart {
				t.Fatalf("重启后工具不得重放,却收到 tool_start: %s", ev.Tool)
			}
		}
		if !strings.Contains(cm2.lastSeen(), "r1") {
			t.Fatalf("重启后模型应看到既有历史(含工具结果),实际:\n%s", cm2.lastSeen())
		}
		if cm2.seenCount() != 1 {
			t.Fatalf("Run2 模型应被调 1 次,实得 %d", cm2.seenCount())
		}
	}
}

// TestGoagentEngineJournalLedger 工具回合落账本:执行前 planned、完成后
// applied 且保留结果——恢复续跑的第二道背书生效(agentloop.Config.Journal)。
func TestGoagentEngineJournalLedger(t *testing.T) {
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	db := t.TempDir() + "/ledger.db"

	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "list_repos", ToolArgs: `{}`})
	fm.Append(toolstest.FakeStep{Content: "查到了"})
	reg := tools.NewRegistry(mock)
	eng, err := NewGoagentEngineWithModelAt(&Config{}, fm, reg, db)
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	defer func() { _ = eng.Close() }()

	sess := newTestSession(t, "sess-ledger")
	ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "列仓库"})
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

	// 从同一库重开账本面,读回账目:恰一条,applied 且保留结果。
	st, err := agentstore.Open(db)
	if err != nil {
		t.Fatalf("重开库: %v", err)
	}
	defer func() { _ = st.Close() }()
	entries, err := st.Journal().List(context.Background(), "sess-ledger")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("应恰 1 条账目,实得 %d: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.Tool != "list_repos" {
		t.Fatalf("账目工具名应为 list_repos,实得 %s", e.Tool)
	}
	if e.State != invocation.StateResultRecorded {
		t.Fatalf("账目终态应为 result_recorded(施加+回录后),实得 %s", e.State)
	}
}

// TestGoagentEngineLedgerResumeCrashWindow 账本背书的崩溃窗口恢复(账本的核心增益):
// 进程死在「账本 executing → 历史回填提交」之间 ⇒ 历史不完整(assistant 要了
// 工具、结果缺失)+ 账目停在 executing。恢复 Run:
//   - 历史校验不再 fail-closed(账本背书合法未完成调用);
//   - resumePending 按账本续跑该调用(sideeffect 闸保证不重复施加);
//   - 模型不会被再问一次那次调用。
func TestGoagentEngineLedgerResumeCrashWindow(t *testing.T) {
	ctx := context.Background()
	db := t.TempDir() + "/crash.db"

	// ── 种子:手工构造崩溃窗口状态 ──
	st, err := agentstore.Open(db)
	if err != nil {
		t.Fatalf("开种子库: %v", err)
	}
	history := []chat.Message{
		{Role: chat.RoleUser, Content: "列一下仓库"},
		{Role: chat.RoleAssistant, ToolCalls: []chat.ToolCall{{
			ID: "call-crash", Name: "list_repos", Arguments: `{}`,
		}}},
		// (工具结果缺失 = 崩溃窗口形态,上面省略即是不完整历史)
	}
	raw, err := json.Marshal(history)
	if err != nil {
		t.Fatalf("序列化历史: %v", err)
	}
	snap := checkpoint.Snapshot{
		RunID:  "sess-crash",
		Seq:    1,
		Status: contract.StatusRunning,
		Fields: map[string]string{"history": string(raw)},
	}
	if err := st.Checkpoints().SaveIfNewer(ctx, snap); err != nil {
		t.Fatalf("种快照: %v", err)
	}
	j := st.Journal()
	if err := j.Plan(ctx, invocation.Entry{
		SessionID: "sess-crash", CallID: "call-crash",
		Tool: "list_repos", ArgsDigest: invocation.Digest([]byte(`{}`)),
		Args: []byte(`{}`), State: invocation.StatePlanned,
	}); err != nil {
		t.Fatalf("种账目: %v", err)
	}
	if _, err := j.Advance(ctx, "sess-crash", "call-crash", invocation.StateExecuting, invocation.Update{}); err != nil {
		t.Fatalf("推进 executing: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("关种子库: %v", err)
	}

	// ── 恢复 Run:模型脚本只有终答(不再被问那次调用) ──
	mock := toolstest.NewMock()
	mock.Repos = []*corebridge.Repo{{Name: "r1"}}
	cm := &captureModel{FakeModel: toolstest.NewFakeModel()}
	cm.Append(toolstest.FakeStep{Content: "恢复完成,仓库 r1 还在"})
	reg := tools.NewRegistry(mock)
	eng, err := NewGoagentEngineWithModelAt(&Config{}, cm, reg, db)
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	defer func() { _ = eng.Close() }()

	sess := newTestSession(t, "sess-crash")
	ch, cancel, err := eng.Run(ctx, sess, engine.Input{Message: "接着查"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	evs := drainAIEvents(t, ch)
	cancel()

	toolStarts := 0
	for _, ev := range evs {
		if ev.Type == engine.EventToolStart && ev.Tool == "list_repos" {
			toolStarts++
		}
		if ev.Type == engine.EventError {
			t.Fatalf("恢复不应报错(账本背书),实得: %s", ev.Content)
		}
	}
	if toolStarts != 1 {
		t.Fatalf("账本续跑应恰好执行 1 次 list_repos,实得 %d", toolStarts)
	}
	if !strings.Contains(cm.lastSeen(), "r1") {
		t.Fatalf("模型应看到续跑回填的工具结果,实际:\n%s", cm.lastSeen())
	}

	// 账目收口:result_recorded。
	st2, err := agentstore.Open(db)
	if err != nil {
		t.Fatalf("重开库: %v", err)
	}
	defer func() { _ = st2.Close() }()
	entries, err := st2.Journal().List(ctx, "sess-crash")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 || entries[0].State != invocation.StateResultRecorded {
		t.Fatalf("账目应收口为 result_recorded,实得 %+v", entries)
	}
}

// TestGoagentEngineApprovalSuspend 危险工具挂起:审批闸 suspend → SSE
// tool_confirm(Token=callID)+ done;工具未执行、账本无记录(挂起不落账)。
func TestGoagentEngineApprovalSuspend(t *testing.T) {
	mock := toolstest.NewMock()
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`})
	cm := &captureModel{FakeModel: fm}
	eng, err := NewGoagentEngineWithModelAt(&Config{}, cm, tools.NewRegistry(mock), t.TempDir()+"/ap.db")
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	defer func() { _ = eng.Close() }()

	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	sess := newTestSession(t, "sess-approve")
	ch, cancel, err := eng.Run(ctx, sess, engine.Input{Message: "跑一下任务"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	evs := drainAIEvents(t, ch)
	cancel()

	var confirms []engine.Event
	for _, ev := range evs {
		if ev.Type == engine.EventToolConfirm {
			confirms = append(confirms, ev)
		}
		if ev.Type == engine.EventError {
			t.Fatalf("意外错误: %s", ev.Content)
		}
	}
	if len(confirms) != 1 || confirms[0].Token == "" || confirms[0].Tool != "run_task" {
		t.Fatalf("应恰一次 tool_confirm(Token=callID, Tool=run_task),实得 %+v", confirms)
	}
	if mock.RunTaskKey() != "" {
		t.Fatalf("挂起态工具不得执行,实得 %s", mock.RunTaskKey())
	}
	if cm.seenCount() != 1 {
		t.Fatalf("挂起后模型不应再被调,实得 %d 次", cm.seenCount())
	}
}

// TestGoagentEngineApprovalRestartAndApprove 旗舰用例:挂起 → 跨重启 →
// 批准续跑。挂起态在检查点里(历史不完整 + awaiting 状态),重启后:
// Run 短路重发 tool_confirm(allowPending 放行),ApproveCall 按标准施加面
// 执行(账本 approved→executing→result_recorded,副作用闸兜底不重复施加)。
func TestGoagentEngineApprovalRestartAndApprove(t *testing.T) {
	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	db := t.TempDir() + "/restart-approve.db"
	callID := ""

	// ── 进程 1:挂起 ──
	mock1 := toolstest.NewMock()
	{
		fm := toolstest.NewFakeModel()
		fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`})
		eng, err := NewGoagentEngineWithModelAt(&Config{}, &captureModel{FakeModel: fm}, tools.NewRegistry(mock1), db)
		if err != nil {
			t.Fatalf("构造引擎1: %v", err)
		}
		sess := newTestSession(t, "sess-ra")
		ch, cancel, err := eng.Run(ctx, sess, engine.Input{Message: "跑一下任务"})
		if err != nil {
			t.Fatalf("Run1: %v", err)
		}
		evs := drainAIEvents(t, ch)
		cancel()
		for _, ev := range evs {
			if ev.Type == engine.EventToolConfirm {
				callID = ev.Token
			}
		}
		if callID == "" {
			t.Fatalf("进程1 未收到挂起 tool_confirm")
		}
		if mock1.RunTaskKey() != "" {
			t.Fatalf("挂起态工具不得执行")
		}
		_ = eng.Close()
	}

	// ── 进程 2:重启 → 短路重发确认卡 → 批准续跑 ──
	mock2 := toolstest.NewMock()
	{
		fm := toolstest.NewFakeModel()
		fm.Append(toolstest.FakeStep{Content: "任务 t1 已触发,完成"})
		eng2raw, err := NewGoagentEngineWithModelAt(&Config{}, &captureModel{FakeModel: fm}, tools.NewRegistry(mock2), db)
		if err != nil {
			t.Fatalf("构造引擎2: %v", err)
		}
		eng2 := eng2raw // 已是 engine.Engine(构造器返回接口)
		approver, ok := eng2raw.(engine.CallApprover)
		if !ok {
			t.Fatalf("goagent 后端应实现 engine.CallApprover")
		}
		_ = eng2
		defer func() { _ = eng2.Close() }()
		sess := newTestSession(t, "sess-ra")

		// 重启后 Run:短路重发确认卡(awaiting 快照放行)。
		ch, cancel, err := eng2.Run(ctx, sess, engine.Input{Message: "继续"})
		if err != nil {
			t.Fatalf("Run2: %v", err)
		}
		evs := drainAIEvents(t, ch)
		cancel()
		reConfirmed := false
		for _, ev := range evs {
			if ev.Type == engine.EventToolConfirm && ev.Token == callID {
				reConfirmed = true
			}
		}
		if !reConfirmed {
			t.Fatalf("重启后应重发确认卡(callID=%s)", callID)
		}

		// 批准续跑:事件流与 Run 同词表。
		ch2, cancel2, err := approver.ApproveCall(ctx, sess, callID)
		if err != nil {
			t.Fatalf("ApproveCall: %v", err)
		}
		evs2 := drainAIEvents(t, ch2)
		cancel2()
		var (
			executed bool
			ended    bool
			gotDone  bool
		)
		for _, ev := range evs2 {
			switch ev.Type {
			case engine.EventToolStart:
				executed = ev.Tool == "run_task"
			case engine.EventToolEnd:
				ended = ev.Tool == "run_task"
			case engine.EventDone:
				gotDone = true
			case engine.EventError:
				t.Fatalf("批准续跑不应报错: %s", ev.Content)
			}
		}
		if !executed || !ended || !gotDone {
			t.Fatalf("批准续跑事件不全: start=%v end=%v done=%v", executed, ended, gotDone)
		}
		if mock2.RunTaskKey() != "t1" {
			t.Fatalf("批准后工具应恰好执行一次,实得 %q", mock2.RunTaskKey())
		}

		// 账目收口:result_recorded。
		st, err := agentstore.Open(db)
		if err != nil {
			t.Fatalf("重开库: %v", err)
		}
		defer func() { _ = st.Close() }()
		entries, err := st.Journal().List(context.Background(), "sess-ra")
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(entries) != 1 || entries[0].State != invocation.StateResultRecorded {
			t.Fatalf("账目应收口 result_recorded,实得 %+v", entries)
		}
	}
}

// TestGoagentEngineApprovalDeny 无写角色:审批闸 deny(副作用不施加,观察
// 回喂模型改道),不弹确认卡,账目收口 rejected。
func TestGoagentEngineApprovalDeny(t *testing.T) {
	mock := toolstest.NewMock()
	fm := toolstest.NewFakeModel()
	fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`})
	fm.Append(toolstest.FakeStep{Content: "好的,不跑了"})
	cm := &captureModel{FakeModel: fm}
	db := t.TempDir() + "/deny.db"
	eng, err := NewGoagentEngineWithModelAt(&Config{}, cm, tools.NewRegistry(mock), db)
	if err != nil {
		t.Fatalf("构造引擎: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 无角色 = 只读(安全侧)→ deny。
	sess := newTestSession(t, "sess-deny")
	ch, cancel, err := eng.Run(context.Background(), sess, engine.Input{Message: "跑任务"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	evs := drainAIEvents(t, ch)
	cancel()
	for _, ev := range evs {
		if ev.Type == engine.EventToolConfirm {
			t.Fatalf("只读角色不应弹确认卡")
		}
		if ev.Type == engine.EventError {
			t.Fatalf("拒绝应体面续跑,不应报错: %s", ev.Content)
		}
	}
	if mock.RunTaskKey() != "" {
		t.Fatalf("拒绝后工具不得执行")
	}
	if !strings.Contains(cm.lastSeen(), "拒绝") {
		t.Fatalf("模型应收到拒绝观察,实际:\n%s", cm.lastSeen())
	}
	st, err := agentstore.Open(db)
	if err != nil {
		t.Fatalf("重开库: %v", err)
	}
	defer func() { _ = st.Close() }()
	entries, err := st.Journal().List(context.Background(), "sess-deny")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 || entries[0].State != invocation.StateRejected {
		t.Fatalf("账目应收口 rejected,实得 %+v", entries)
	}
}

// TestGoagentEngineApprovalParkedMessage 挂起期消息不丢:挂起期间用户发来的
// 消息暂存(重启也保),批准续跑完成后作为下一轮投递——同一 SSE 流,
// 用户无感。
func TestGoagentEngineApprovalParkedMessage(t *testing.T) {
	ctx := authz.WithRole(context.Background(), authz.RoleAdmin)
	db := t.TempDir() + "/parked.db"
	callID := ""

	// ── 进程 1:挂起 + 挂起期再发一条消息(被暂存) ──
	{
		fm := toolstest.NewFakeModel()
		fm.Append(toolstest.FakeStep{ToolName: "run_task", ToolArgs: `{"task_key":"t1"}`})
		eng, err := NewGoagentEngineWithModelAt(&Config{}, &captureModel{FakeModel: fm}, tools.NewRegistry(toolstest.NewMock()), db)
		if err != nil {
			t.Fatalf("构造引擎1: %v", err)
		}
		sess := newTestSession(t, "sess-park")
		ch, cancel, err := eng.Run(ctx, sess, engine.Input{Message: "跑一下任务"})
		if err != nil {
			t.Fatalf("Run1: %v", err)
		}
		evs := drainAIEvents(t, ch)
		cancel()
		for _, ev := range evs {
			if ev.Type == engine.EventToolConfirm {
				callID = ev.Token
			}
		}
		if callID == "" {
			t.Fatalf("未收到确认卡")
		}

		// 挂起期用户又发一条:Run 短路(waiting)→ 暂存。
		ch2, cancel2, err := eng.Run(ctx, sess, engine.Input{Message: "顺便看下仓库"})
		if err != nil {
			t.Fatalf("Run2(挂起期): %v", err)
		}
		evs2 := drainAIEvents(t, ch2)
		cancel2()
		for _, ev := range evs2 {
			if ev.Type != engine.EventToolConfirm && ev.Type != engine.EventDone && ev.Type != engine.EventStart {
				t.Fatalf("挂起期 Run 只应重发确认卡,收到 %s", ev.Type)
			}
		}

		// 暂存落库断言(独立读路径)。
		st, err := agentstore.Open(db)
		if err != nil {
			t.Fatalf("开库: %v", err)
		}
		parked, has, err := st.Parking().Parked(context.Background(), "sess-park")
		if err != nil {
			t.Fatalf("读暂存: %v", err)
		}
		if !has || parked != "顺便看下仓库" {
			t.Fatalf("挂起期消息应已暂存,实得 has=%v %q", has, parked)
		}
		_ = st.Close()
		_ = eng.Close()
	}

	// ── 进程 2:重启 → 批准续跑 → 暂存自动投递 ──
	{
		mock2 := toolstest.NewMock()
		mock2.Repos = []*corebridge.Repo{{Name: "r1"}}
		fm := toolstest.NewFakeModel()
		fm.Append(toolstest.FakeStep{Content: "任务 t1 已触发,完成"})  // 批准续跑的终答
		fm.Append(toolstest.FakeStep{Content: "另外,仓库 r1 也查好了"}) // 暂存投递轮的终答
		eng2raw, err := NewGoagentEngineWithModelAt(&Config{}, &captureModel{FakeModel: fm}, tools.NewRegistry(mock2), db)
		if err != nil {
			t.Fatalf("构造引擎2: %v", err)
		}
		approver := eng2raw.(engine.CallApprover)
		eng2 := eng2raw.(interface{ Close() error })
		defer func() { _ = eng2.Close() }()
		sess := newTestSession(t, "sess-park")

		// 批准续跑 + 暂存投递:同一事件流,收到两个 done。
		ch, cancel, err := approver.ApproveCall(ctx, sess, callID)
		if err != nil {
			t.Fatalf("ApproveCall: %v", err)
		}
		var (
			toolExecuted bool
			dones        int
			lastDelta    string
		)
		for ev := range ch {
			switch ev.Type {
			case engine.EventToolStart:
				toolExecuted = ev.Tool == "run_task"
			case engine.EventDelta:
				lastDelta = ev.Content
			case engine.EventDone:
				dones++
			case engine.EventError:
				t.Fatalf("批准+投递不应报错: %s", ev.Content)
			}
		}
		cancel()
		if !toolExecuted || dones != 2 {
			t.Fatalf("批准应执行工具且含两轮收口(确认轮+暂存轮),实得 exec=%v dones=%d", toolExecuted, dones)
		}
		if lastDelta != "另外,仓库 r1 也查好了" {
			t.Fatalf("暂存消息应已投递(最后一轮 delta),实得 %q", lastDelta)
		}

		// 暂存已清。
		st, err := agentstore.Open(db)
		if err != nil {
			t.Fatalf("重开库: %v", err)
		}
		defer func() { _ = st.Close() }()
		_, has, err := st.Parking().Parked(context.Background(), "sess-park")
		if err != nil {
			t.Fatalf("读暂存: %v", err)
		}
		if has {
			t.Fatalf("投递后暂存应已清除")
		}
	}
}
