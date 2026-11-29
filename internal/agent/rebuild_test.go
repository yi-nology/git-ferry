package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
)

// TestSessionStoreRebuild 重建钩子语义:miss/过期走重建;无钩子或重建
// 失败 ⇒ 404(旧行为);重建出的会话挂在 store 上且带全新 TTL。
func TestSessionStoreRebuild(t *testing.T) {
	st := NewSessionStore(30*time.Minute, 20)

	// 无钩子:旧行为(重启即 404)。
	_, err := st.Get("ghost")
	assert.ErrorIs(t, err, ErrSessionNotFound)

	st.SetRebuilder(func(id string) ([]Message, string, bool) {
		if id != "s-re" {
			return nil, "", false
		}
		return []Message{
			{Role: "user", Content: "你好"},
			{Role: "assistant", Content: "在"},
		}, "read_only", true
	})

	// miss → 重建成功。
	s, err := st.Get("s-re")
	require.NoError(t, err)
	assert.Equal(t, []Message{
		{Role: "user", Content: "你好"},
		{Role: "assistant", Content: "在"},
	}, s.Messages)
	assert.Equal(t, "read_only", s.permMode)

	// 重建的会话挂在 store 上(Append 可用),再次 Get 命中内存不重复重建。
	s.Append("user", "第二句")
	got, err := st.Get("s-re")
	require.NoError(t, err)
	assert.Same(t, s, got)
	assert.Len(t, got.Messages, 3)

	// 未知 id:重建失败 ⇒ 404。
	_, err = st.Get("ghost-2")
	assert.ErrorIs(t, err, ErrSessionNotFound)

	// 过期路径:内存行过期 → 先删 → 重建出全新实例(静态钩子投影 2 条)。
	s.LastAt = time.Now().Add(-time.Hour)
	got, err = st.Get("s-re")
	require.NoError(t, err)
	assert.NotSame(t, s, got)
	assert.Len(t, got.Messages, 2)
}

// TestRunnerRebuildAfterRestart 跨「进程重启」(新 Runner 同一检查点库):
// 同一 session_id 不 404 —— 历史投影回来,下一轮模型看到既有历史。
func TestRunnerRebuildAfterRestart(t *testing.T) {
	db := t.TempDir() + "/rebuild.db"
	mock := toolstest.NewMock()

	// —— 第一个"进程":聊一轮,历史进检查点。 ——
	fm1 := &captureModel{FakeModel: toolstest.NewFakeModel()}
	fm1.Append(toolstest.FakeStep{Content: "第一轮答案"})
	eng1, err := NewGoagentEngineWithModelAt(&Config{}, fm1, tools.NewRegistry(mock), db)
	require.NoError(t, err)
	if _, ok := eng1.(engine.SessionRebuilder); !ok {
		t.Fatal("内置后端应实现 engine.SessionRebuilder")
	}
	r1 := NewRunner(eng1, 2)
	sess1 := r1.Sessions().Create()
	ch, cancel, err := r1.Run(context.Background(), sess1, "第一问")
	require.NoError(t, err)
	text1, _ := drainEvents(t, ch)
	cancel()
	require.Equal(t, "第一轮答案", text1)
	require.NoError(t, r1.Close()) // 关引擎即关检查点库,模拟进程退出

	// —— 第二个"进程":同库新引擎。 ——
	fm2 := &captureModel{FakeModel: toolstest.NewFakeModel()}
	fm2.Append(toolstest.FakeStep{Content: "第二轮答案"})
	eng2, err := NewGoagentEngineWithModelAt(&Config{}, fm2, tools.NewRegistry(mock), db)
	require.NoError(t, err)
	r2 := NewRunner(eng2, 2)
	defer func() { _ = r2.Close() }()

	// 同 session_id:不 404,历史从检查点投影回来。
	sess2, err := r2.Sessions().Get(sess1.ID)
	require.NoError(t, err)
	var lines []string
	for _, m := range sess2.Messages {
		lines = append(lines, m.Role+":"+m.Content)
	}
	assert.Contains(t, lines, "user:第一问")
	assert.Contains(t, lines, "assistant:第一轮答案")

	// 再聊一轮:模型输入里带着第一轮的历史。
	ch2, cancel2, err := r2.Run(context.Background(), sess2, "第二问")
	require.NoError(t, err)
	text2, _ := drainEvents(t, ch2)
	cancel2()
	assert.Equal(t, "第二轮答案", text2)
	seen := fm2.lastSeen()
	assert.Contains(t, seen, "第一问")
	assert.Contains(t, seen, "第一轮答案")

	// 未知会话仍 404(重建不凭空造会话)。
	_, err = r2.Sessions().Get("no-such-session")
	assert.ErrorIs(t, err, ErrSessionNotFound)
}
