// janitor.go 会话库 TTL 清理:快照 / 调用账本 / 挂起暂存三张表按 updated_at
// 过期回收,防 SQLite 随会话数无限增长。
//
// 判定语义(确定性,不猜):
//   - 快照:超保留期即清 —— 会话内存面 TTL 更短(30min),磁盘面只是
//     跨重启恢复窗口,超窗会话本就该 404 重开;
//   - 账本:**未收口账目(执行中/结果未回填)只要其快照还在就绝不清** ——
//     journalLegitimate 要拿它给会话历史背书,清了恢复即 fail-closed 报废;
//     终态账目与孤儿账目(快照已清)按期回收;
//   - 暂存:超期即清 —— 审批流应在分钟级收口,7 天前的暂存消息已无投递意义。
//
// 三表不建 updated_at 索引:单部署会话量级(千行级)全扫即微秒级,
// 索引反而增加写路径成本。
package agentstore

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/oekit/concurrency/loop"
	"github.com/oekit/logx"
	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/invocation"
)

const (
	// DefaultJanitorInterval 默认清扫间隔(轮次完成后起算,清理类语义)。
	DefaultJanitorInterval = time.Hour
	// DefaultRetention 默认保留期:快照/账目/暂存超过该时长未更新即清。
	// 7 天 —— 覆盖跨周末的重启恢复;更早的会话按过期处理。
	DefaultRetention = 7 * 24 * time.Hour
)

// logger 本包日志出口(经 logx 门面,调用时解析)。
var logger = logx.Delegating("agentstore")

// StartJanitor 启动周期清理;interval/retention <= 0 取默认值。
// 幂等:已在跑则 no-op。生命周期挂在 Store 上,Close 时停并排水。
func (s *Store) StartJanitor(interval, retention time.Duration) {
	if interval <= 0 {
		interval = DefaultJanitorInterval
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.janitorLoop != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.janitorCancel = cancel
	s.janitorLoop = loop.Run(ctx, loop.Config{
		Interval:     interval,
		IntervalMode: loop.IntervalAfterCompletion,
		FirstDelay:   interval,
		Name:         "agentstore-janitor",
	}, func(ctx context.Context) {
		n, err := s.PurgeBefore(ctx, time.Now().Add(-retention))
		if err != nil {
			logger.Warn("agentstore 过期清理失败", "error", err)
			return
		}
		if n > 0 {
			logger.Info("agentstore 清理过期行", "rows", n, "retention", retention.String())
		}
	})
}

// PurgeBefore 清理 updated_at < cutoff 的行,返回删除总行数。
// 幂等可重入;崩溃中断下次继续(三表各自独立收敛,无需事务)。
func (s *Store) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	ts := cutoff.Unix()
	var total int64

	// 1) 快照先行:清掉后其账目在下一步变成孤儿,同轮一起收敛。
	n, err := execCount(ctx, s.db, `DELETE FROM agent_snapshots WHERE updated_at < ?`, ts)
	if err != nil {
		return total, errors.Wrap(err, "清理过期快照失败")
	}
	total += n

	// 2) 账本:终态超期,或快照已不在(孤儿)。未收口且快照仍在的行两支都不命中 ⇒ 保留。
	//    终态词表从 kernel 推导(AllStates − Unfinished),内核增删状态自动跟随。
	term := terminalStates()
	if len(term) > 0 {
		args := make([]any, 0, 1+len(term))
		args = append(args, ts)
		for _, st := range term {
			args = append(args, st)
		}
		// 占位符串由 term 长度决定(全部是 "?"),状态值来自 invocation.AllStates() 内核词表。
		q := `DELETE FROM agent_invocations WHERE updated_at < ? AND (state IN (` + //nolint:gosec // 无外部输入进 SQL 文本
			placeholders(len(term)) + `) OR session_id NOT IN (SELECT run_id FROM agent_snapshots))`
		n, err := execCount(ctx, s.db, q, args...)
		if err != nil {
			return total, errors.Wrap(err, "清理过期账目失败")
		}
		total += n
	}

	// 3) 暂存消息。
	n, err = execCount(ctx, s.db, `DELETE FROM agent_parked WHERE updated_at < ?`, ts)
	if err != nil {
		return total, errors.Wrap(err, "清理过期暂存失败")
	}
	total += n
	return total, nil
}

// ensureUpdatedAtColumns 为旧库补 updated_at 列(幂等):新库建表已带列跳过;
// 旧库 ALTER 补列后存量行为 0,统一回填当前时间 —— 给足一个完整保留期,
// 不把迁移瞬间的存量行当过期清掉。表名/语句全部是包内字面量。
func ensureUpdatedAtColumns(ctx context.Context, db *sql.DB) error {
	for _, m := range []struct {
		pragma   string
		alter    string
		backfill string
	}{
		{
			pragma:   `PRAGMA table_info(agent_snapshots)`,
			alter:    `ALTER TABLE agent_snapshots ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
			backfill: `UPDATE agent_snapshots SET updated_at = ? WHERE updated_at = 0`,
		},
		{
			pragma:   `PRAGMA table_info(agent_invocations)`,
			alter:    `ALTER TABLE agent_invocations ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
			backfill: `UPDATE agent_invocations SET updated_at = ? WHERE updated_at = 0`,
		},
		{
			pragma:   `PRAGMA table_info(agent_parked)`,
			alter:    `ALTER TABLE agent_parked ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
			backfill: `UPDATE agent_parked SET updated_at = ? WHERE updated_at = 0`,
		},
	} {
		has, err := hasColumn(ctx, db, m.pragma, "updated_at")
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := db.ExecContext(ctx, m.alter); err != nil {
			return errors.Wrap(err, "补 updated_at 列失败", "pragma", m.pragma)
		}
		if _, err := db.ExecContext(ctx, m.backfill, time.Now().Unix()); err != nil {
			return errors.Wrap(err, "回填 updated_at 失败", "pragma", m.pragma)
		}
	}
	return nil
}

// hasColumn 执行一条 PRAGMA table_info,扫到目标列名即 true。
// PRAGMA 结果列(cid/name/type/notnull/dflt_value/pk)类型混杂,统一按 any 取。
func hasColumn(ctx context.Context, db *sql.DB, pragma, name string) (bool, error) {
	rows, err := db.QueryContext(ctx, pragma)
	if err != nil {
		return false, errors.Wrap(err, "读取表结构失败", "pragma", pragma)
	}
	defer func() { _ = rows.Close() }()
	cols := make([]any, 6)
	ptrs := make([]any, 6)
	for i := range cols {
		ptrs[i] = &cols[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return false, errors.Wrap(err, "扫描表结构行失败", "pragma", pragma)
		}
		if colName, ok := cols[1].(string); ok && colName == name {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, errors.Wrap(err, "遍历表结构失败", "pragma", pragma)
	}
	return false, nil
}

// terminalStates 终态词表(恢复时无需动作的状态),从 kernel 单源推导。
func terminalStates() []string {
	all := invocation.AllStates()
	out := make([]string, 0, len(all))
	for _, st := range all {
		if !invocation.Unfinished(st) {
			out = append(out, string(st))
		}
	}
	return out
}

// placeholders 生成 n 个 "?" 占位符(逗号分隔)。n 由内核词表长度决定。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// execCount 执行 DELETE 并返回影响行数。
func execCount(ctx context.Context, db *sql.DB, query string, args ...any) (int64, error) {
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, errors.Wrap(err, "读取影响行数失败")
	}
	return n, nil
}
