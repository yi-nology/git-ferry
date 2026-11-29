package agentstore_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/invocation"

	"github.com/yi-nology/git-ferry/internal/agent/agentstore"
)

// rawDB 以第二条连接直连同一 SQLite 文件(测试专用:改 updated_at 制造"旧行")。
// WAL 模式下多连接并发安全;busy_timeout 防写锁瞬时冲突。
func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("直连测试库失败: %v", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		_ = db.Close()
		t.Fatalf("设置 busy_timeout 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestPurgeBefore_FreshKeptExpiredPurged 基本口径:新鲜行全留,超期行全清。
func TestPurgeBefore_FreshKeptExpiredPurged(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "janitor.db")
	st, err := agentstore.Open(path)
	if err != nil {
		t.Fatalf("打开会话库: %v", err)
	}
	defer func() { _ = st.Close() }()

	if err := st.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "s-fresh", Seq: 1, Status: "running"}); err != nil {
		t.Fatalf("写入快照: %v", err)
	}
	if err := st.Journal().Plan(ctx, invocationEntry("s-fresh", "c-fresh", "list_repos", `{}`)); err != nil {
		t.Fatalf("落账: %v", err)
	}
	if err := st.Parking().Park(ctx, "s-fresh", "稍后处理"); err != nil {
		t.Fatalf("暂存: %v", err)
	}

	// 过去的 cutoff:新鲜行全部保留。
	n, err := st.PurgeBefore(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("PurgeBefore(过去): %v", err)
	}
	if n != 0 {
		t.Fatalf("新鲜行不应被清,实删 %d", n)
	}
	if _, err := st.Load(ctx, "s-fresh"); err != nil {
		t.Fatalf("新鲜快照应保留: %v", err)
	}
	if _, err := st.Journal().Get(ctx, "s-fresh", "c-fresh"); err != nil {
		t.Fatalf("新鲜账目应保留: %v", err)
	}
	if _, ok, err := st.Parking().Parked(ctx, "s-fresh"); err != nil || !ok {
		t.Fatalf("新鲜暂存应保留: ok=%v err=%v", ok, err)
	}

	// 未来的 cutoff:全部超期 ⇒ 三表清空。
	n, err = st.PurgeBefore(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("PurgeBefore(未来): %v", err)
	}
	if n != 3 {
		t.Fatalf("应清 3 行(快照/账目/暂存),实删 %d", n)
	}
	if _, err := st.Load(ctx, "s-fresh"); !errors.Is(err, checkpoint.ErrNotFound) {
		t.Fatalf("快照应已清,实得 err=%v", err)
	}
	if _, err := st.Journal().Get(ctx, "s-fresh", "c-fresh"); !errors.Is(err, invocation.ErrNotFound) {
		t.Fatalf("账目应已清,实得 err=%v", err)
	}
	if _, ok, err := st.Parking().Parked(ctx, "s-fresh"); err != nil || ok {
		t.Fatalf("暂存应已清: ok=%v err=%v", ok, err)
	}
}

// TestPurgeBefore_KeepsUnfinishedWithLiveSnapshot 崩溃窗口判据:
// 未收口账目即使超期,只要其快照还在(会话活着)就绝不能清 ——
// journalLegitimate 要拿它给历史背书,清了恢复即 fail-closed 报废。
// 终态账目与孤儿账目(无快照)则按期回收。
func TestPurgeBefore_KeepsUnfinishedWithLiveSnapshot(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "janitor-keep.db")
	st, err := agentstore.Open(path)
	if err != nil {
		t.Fatalf("打开会话库: %v", err)
	}
	defer func() { _ = st.Close() }()
	raw := rawDB(t, path)

	// 活跃会话:新鲜快照 + 未收口(executing)账目。
	if err := st.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "s-live", Seq: 1, Status: "running"}); err != nil {
		t.Fatalf("写入快照: %v", err)
	}
	unfinished := invocationEntry("s-live", "c-unfinished", "run_task", `{"x":1}`)
	unfinished.State = invocation.StateExecuting
	if err := st.Journal().Plan(ctx, unfinished); err != nil {
		t.Fatalf("落未收口账: %v", err)
	}
	// 同会话的终态账目。
	terminal := invocationEntry("s-live", "c-terminal", "list_repos", `{}`)
	terminal.State = invocation.StateResultRecorded
	if err := st.Journal().Plan(ctx, terminal); err != nil {
		t.Fatalf("落终态账: %v", err)
	}
	// 孤儿账目:有账无快照(崩溃在首次提交前)。
	orphan := invocationEntry("s-ghost", "c-orphan", "list_repos", `{}`)
	if err := st.Journal().Plan(ctx, orphan); err != nil {
		t.Fatalf("落孤儿账: %v", err)
	}
	// 把三条账目全部拨老(快照保持新鲜)。
	if _, err := raw.Exec(`UPDATE agent_invocations SET updated_at = 0`); err != nil {
		t.Fatalf("拨老账目失败: %v", err)
	}

	// cutoff = now-1h:老账目(0)全部命中年龄条件,但只有终态/孤儿会被清。
	n, err := st.PurgeBefore(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("PurgeBefore: %v", err)
	}
	if n != 2 {
		t.Fatalf("应清 2 行(终态+孤儿),未收口且快照活着的必须保留;实删 %d", n)
	}
	if _, err := st.Journal().Get(ctx, "s-live", "c-unfinished"); err != nil {
		t.Fatalf("未收口账目(快照存活)必须保留: %v", err)
	}
	if _, err := st.Journal().Get(ctx, "s-live", "c-terminal"); !errors.Is(err, invocation.ErrNotFound) {
		t.Fatalf("超期终态账目应清,实得 err=%v", err)
	}
	if _, err := st.Journal().Get(ctx, "s-ghost", "c-orphan"); !errors.Is(err, invocation.ErrNotFound) {
		t.Fatalf("超期孤儿账目应清,实得 err=%v", err)
	}
	if _, err := st.Load(ctx, "s-live"); err != nil {
		t.Fatalf("新鲜快照必须保留: %v", err)
	}
}

// TestPurgeBefore_SnapshotPurgedThenOrphanedEntriesFollow 快照超期先清,
// 其未收口账目同轮作为孤儿一起收敛 —— 两表不留下互相引用的半截状态。
func TestPurgeBefore_SnapshotPurgedThenOrphanedEntriesFollow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "janitor-orphan.db")
	st, err := agentstore.Open(path)
	if err != nil {
		t.Fatalf("打开会话库: %v", err)
	}
	defer func() { _ = st.Close() }()
	raw := rawDB(t, path)

	if err := st.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "s-dead", Seq: 1, Status: "running"}); err != nil {
		t.Fatalf("写入快照: %v", err)
	}
	unfinished := invocationEntry("s-dead", "c-stuck", "run_task", `{}`)
	unfinished.State = invocation.StateExecuting
	if err := st.Journal().Plan(ctx, unfinished); err != nil {
		t.Fatalf("落账: %v", err)
	}
	if _, err := raw.Exec(`UPDATE agent_snapshots SET updated_at = 0`); err != nil {
		t.Fatalf("拨老快照失败: %v", err)
	}
	if _, err := raw.Exec(`UPDATE agent_invocations SET updated_at = 0`); err != nil {
		t.Fatalf("拨老账目失败: %v", err)
	}

	n, err := st.PurgeBefore(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("PurgeBefore: %v", err)
	}
	if n != 2 {
		t.Fatalf("快照与孤儿账目应同轮清 2 行,实删 %d", n)
	}
	if _, err := st.Load(ctx, "s-dead"); !errors.Is(err, checkpoint.ErrNotFound) {
		t.Fatalf("超期快照应清,实得 err=%v", err)
	}
	if _, err := st.Journal().Get(ctx, "s-dead", "c-stuck"); !errors.Is(err, invocation.ErrNotFound) {
		t.Fatalf("孤儿账目应随快照清,实得 err=%v", err)
	}
}

// TestOpen_MigratesLegacySchema 旧库(无 updated_at 列)迁移:
// 补列 + 存量行回填当前时间(给足保留期,不被首轮清扫误杀)。
func TestOpen_MigratesLegacySchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("建旧库失败: %v", err)
	}
	// 旧版三表(无 updated_at)。
	for _, ddl := range []string{
		`CREATE TABLE agent_snapshots (
			run_id  TEXT PRIMARY KEY,
			seq     INTEGER NOT NULL,
			status  TEXT NOT NULL DEFAULT '',
			done    TEXT NOT NULL DEFAULT '[]',
			fields  TEXT NOT NULL DEFAULT '{}'
		)`,
		`CREATE TABLE agent_invocations (
			seq         INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id  TEXT    NOT NULL,
			call_id     TEXT    NOT NULL,
			tool        TEXT    NOT NULL DEFAULT '',
			args_digest TEXT    NOT NULL DEFAULT '',
			args        BLOB,
			state       TEXT    NOT NULL,
			result      BLOB,
			reason      TEXT    NOT NULL DEFAULT '',
			UNIQUE (session_id, call_id)
		)`,
		`CREATE TABLE agent_parked (
			session_id TEXT PRIMARY KEY,
			message    TEXT NOT NULL
		)`,
		`INSERT INTO agent_snapshots (run_id, seq, status) VALUES ('s-old', 1, 'running')`,
		`INSERT INTO agent_invocations (session_id, call_id, state) VALUES ('s-old', 'c-old', 'result_recorded')`,
		`INSERT INTO agent_parked (session_id, message) VALUES ('s-old', '旧消息')`,
	} {
		if _, err := raw.Exec(ddl); err != nil {
			_ = raw.Close()
			t.Fatalf("造旧库失败: %v", err)
		}
	}
	_ = raw.Close()

	st, err := agentstore.Open(path)
	if err != nil {
		t.Fatalf("Open 旧库应成功(迁移): %v", err)
	}
	defer func() { _ = st.Close() }()

	// 迁移后:新写路径可用(列已补)。
	if err := st.SaveIfNewer(context.Background(), checkpoint.Snapshot{RunID: "s-new", Seq: 1}); err != nil {
		t.Fatalf("迁移后写入失败: %v", err)
	}

	// 存量行回填为当前时间(而非 0)⇒ 过去的 cutoff 清不掉它。
	check := rawDB(t, path)
	var updated int64
	if err := check.QueryRow(`SELECT updated_at FROM agent_snapshots WHERE run_id = 's-old'`).Scan(&updated); err != nil {
		t.Fatalf("读存量行 updated_at 失败: %v", err)
	}
	if updated == 0 {
		t.Fatalf("存量行应回填当前时间,实得 0(会被首轮清扫误杀)")
	}
	n, err := st.PurgeBefore(context.Background(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("PurgeBefore: %v", err)
	}
	if n != 0 {
		t.Fatalf("回填后的存量行不应被过去 cutoff 清掉,实删 %d", n)
	}
}

// TestStartJanitor_PurgesAndCloseStops janitor 周期驱动 + Close 排水停止。
func TestStartJanitor_PurgesAndCloseStops(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "janitor-loop.db")
	st, err := agentstore.Open(path)
	if err != nil {
		t.Fatalf("打开会话库: %v", err)
	}
	// Close 同时停 janitor(本测试末尾调用)。

	if err := st.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "s-stale", Seq: 1}); err != nil {
		t.Fatalf("写入超期快照: %v", err)
	}
	if err := st.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "s-keep", Seq: 1}); err != nil {
		t.Fatalf("写入新鲜快照: %v", err)
	}
	raw := rawDB(t, path)
	if _, err := raw.Exec(`UPDATE agent_snapshots SET updated_at = 0 WHERE run_id = 's-stale'`); err != nil {
		t.Fatalf("拨老快照失败: %v", err)
	}

	// 间隔 20ms、保留期 1h:超期行(0)首轮即清,新鲜行保留。
	st.StartJanitor(20*time.Millisecond, time.Hour)
	st.StartJanitor(0, 0) // 幂等:重复启动 no-op

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := st.Load(ctx, "s-stale"); errors.Is(err, checkpoint.ErrNotFound) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("janitor 未在期限内清掉超期行")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := st.Load(ctx, "s-keep"); err != nil {
		t.Fatalf("新鲜行不应被 janitor 清掉: %v", err)
	}

	// Close:停 janitor(排水)后关库,不挂不炸。
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
