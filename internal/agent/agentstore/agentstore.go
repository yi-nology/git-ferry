// Package agentstore 会话检查点存储(SQLite WAL)与进程内协调面。
//
// 为什么不用 goagent-runtime 的 sqliteadapter:git-ferry-core/model 生产代码
// 静态引入 glebarez sqlite 驱动(DSN 支持 sqlite 形态),而 sqliteadapter 引
// modernc——两者都在 init 里 sql.Register("sqlite") 同名注册,同二进制 init
// 即炸(实测:agent 测试 panic)。本包用同一 glebarez 驱动实现 kernel
// checkpoint.StoreCAS,序号单调判据仍在 kernel Committer(SeqGate +
// SaveIfNewer 契约);副作用闸走 kernel coord 适配器(判定逻辑单源),
// 后端用 coord 内存后端(单进程声明),详见 memory.go。
package agentstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"

	"github.com/oekit/concurrency/loop"
	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/coord"
	"github.com/yi-nology/goagent-kernel/sideeffect"

	_ "github.com/glebarez/go-sqlite"
)

// ensureSchema 建表语句(幂等)。updated_at 为 TTL 清理锚点(见 janitor.go)。
const ensureSchema = `
CREATE TABLE IF NOT EXISTS agent_snapshots (
	run_id  TEXT PRIMARY KEY,
	seq     INTEGER NOT NULL,
	status  TEXT NOT NULL DEFAULT '',
	done    TEXT NOT NULL DEFAULT '[]',
	fields  TEXT NOT NULL DEFAULT '{}',
	schema_version INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
)`

// Store 会话检查点存储(SQLite WAL)。实现 kernel checkpoint.StoreCAS。
type Store struct {
	db *sql.DB

	// janitor 生命周期(StartJanitor 启动,Close 停止排水)。
	mu            sync.Mutex
	janitorCancel context.CancelFunc
	janitorLoop   *loop.Loop
}

// Open 打开(或建)SQLite 会话库并初始化 schema。
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("agent 会话库路径为空(匿名库 = 历史无处可寻)")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, errors.Wrap(err, "打开 agent 会话库失败", "path", path)
	}
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000"} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, errors.Wrapf(err, "设置 pragma 失败: %s", pragma)
		}
	}
	if _, err := db.Exec(ensureSchema); err != nil {
		_ = db.Close()
		return nil, errors.Wrap(err, "初始化 schema 失败")
	}
	if _, err := db.Exec(ensureJournalSchema); err != nil {
		_ = db.Close()
		return nil, errors.Wrap(err, "初始化账本 schema 失败")
	}
	if _, err := db.Exec(ensureParkedSchema); err != nil {
		_ = db.Close()
		return nil, errors.Wrap(err, "初始化暂存 schema 失败")
	}
	// 旧库补 updated_at 列(幂等,新库建表已带列即跳过)。
	if err := ensureUpdatedAtColumns(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// 旧库补 schema_version 列(幂等;kernel v0.97 #687 契约)。
	if err := ensureSnapshotSchemaVersion(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// ensureSnapshotSchemaVersion 为旧库补 schema_version 列(幂等)。
//
// kernel v0.97 起 Snapshot.SchemaVersion 是快照格式的版本锚:使用版本位的
// 宿主必须逐字保真该字段。旧库补列后存量行按初版语义(0)解释,无需回填。
func ensureSnapshotSchemaVersion(ctx context.Context, db *sql.DB) error {
	has, err := hasColumn(ctx, db, `PRAGMA table_info(agent_snapshots)`, "schema_version")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := db.ExecContext(ctx,
		`ALTER TABLE agent_snapshots ADD COLUMN schema_version INTEGER NOT NULL DEFAULT 0`); err != nil {
		return errors.Wrap(err, "补 schema_version 列失败")
	}
	return nil
}

// Checkpoints 进度快照面(Store 本体实现 StoreCAS)。
func (s *Store) Checkpoints() checkpoint.StoreCAS { return s }

// Effects 副作用闸面(kernel coord 判据 + 进程内内存后端,见 memory.go)。
func (s *Store) Effects() sideeffect.Store {
	return mustStoreAdapter(coord.NewMemoryBackend())
}

// SaveIfNewer 仅当已持久化序号严格小于 s.Seq 才写入,否则 ErrStaleSeq 且不写。
// BEGIN IMMEDIATE 串行化并发写;单进程内还有 loop 的 SeqGate 前置过滤。
// Seq == 0 必须拒(非真实提交,契约条款)。
func (s *Store) SaveIfNewer(ctx context.Context, s2 checkpoint.Snapshot) error { //nolint:gocritic // checkpoint.StoreCAS 契约要求值语义
	if s2.Seq == 0 {
		return checkpoint.ErrStaleSeq
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "开启事务失败")
	}
	defer func() { _ = tx.Rollback() }()
	var cur uint64
	err = tx.QueryRowContext(ctx, `SELECT seq FROM agent_snapshots WHERE run_id = ?`, s2.RunID).Scan(&cur)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		cur = 0
	case err != nil:
		return errors.Wrap(err, "读取快照序号失败", "run", s2.RunID)
	}
	if s2.Seq <= cur {
		return checkpoint.ErrStaleSeq
	}
	doneJSON, err := json.Marshal(s2.Done)
	if err != nil {
		return errors.Wrap(err, "序列化 done 失败")
	}
	fieldsJSON, err := json.Marshal(s2.Fields)
	if err != nil {
		return errors.Wrap(err, "序列化 fields 失败")
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO agent_snapshots (run_id, seq, status, done, fields, schema_version, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s2.RunID, s2.Seq, s2.Status, string(doneJSON), string(fieldsJSON), s2.SchemaVersion, time.Now().Unix()); err != nil {
		return errors.Wrap(err, "写入快照失败", "run", s2.RunID)
	}
	return tx.Commit()
}

// Load 无记录返回 checkpoint.ErrNotFound(不得返回零值对)。
func (s *Store) Load(ctx context.Context, runID string) (checkpoint.Snapshot, error) {
	var (
		seq     uint64
		status  string
		done    string
		fields  string
		schemaV uint32
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT seq, status, done, fields, schema_version FROM agent_snapshots WHERE run_id = ?`, runID,
	).Scan(&seq, &status, &done, &fields, &schemaV)
	if errors.Is(err, sql.ErrNoRows) {
		return checkpoint.Snapshot{}, checkpoint.ErrNotFound
	}
	if err != nil {
		return checkpoint.Snapshot{}, errors.Wrap(err, "读取会话快照失败")
	}
	snap := checkpoint.Snapshot{RunID: runID, Seq: seq, Status: status, SchemaVersion: schemaV}
	if err := json.Unmarshal([]byte(done), &snap.Done); err != nil {
		return checkpoint.Snapshot{}, errors.Wrap(err, "反序列化 done 失败")
	}
	if err := json.Unmarshal([]byte(fields), &snap.Fields); err != nil {
		return checkpoint.Snapshot{}, errors.Wrap(err, "反序列化 fields 失败")
	}
	return snap, nil
}

// Close 停 janitor(排水)并关库。幂等:重复 Close 只关一次 db。
func (s *Store) Close() error {
	s.mu.Lock()
	cancel, l := s.janitorCancel, s.janitorLoop
	s.janitorCancel, s.janitorLoop = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if l != nil {
		l.Wait() // 排水:在飞的清理轮次收尾后再关库
	}
	return s.db.Close()
}

// 编译期断言:Store 实现 kernel StoreCAS 契约。
var _ checkpoint.StoreCAS = (*Store)(nil)
