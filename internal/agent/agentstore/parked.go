package agentstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/oekit/pkg/errors"
)

// ParkedStore 挂起期消息暂存面:审批挂起(awaiting)期间用户发来的消息
// 落这里,批准续跑完成后投递。独立于检查点 Fields——loop 的 commit 会
// 整体覆写 Fields,暂存放那里会被 approve 驱动的提交抹掉。
type ParkedStore interface {
	// Park 暂存一条消息(同会话覆盖:最新意图为准)。
	Park(ctx context.Context, sessionID, message string) error
	// Parked 取暂存消息;无暂存返回 ("", false, nil)。
	Parked(ctx context.Context, sessionID string) (string, bool, error)
	// Clear 清除暂存(投递后)。
	Clear(ctx context.Context, sessionID string) error
}

// ensureParkedSchema 暂存表(幂等)。updated_at 为 TTL 清理锚点(见 janitor.go)。
const ensureParkedSchema = `
CREATE TABLE IF NOT EXISTS agent_parked (
	session_id TEXT PRIMARY KEY,
	message    TEXT NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0
)`

// sqlParked SQLite 暂存实现。
type sqlParked struct {
	db *sql.DB
}

// Parking 挂起期消息暂存面。
func (s *Store) Parking() ParkedStore { return &sqlParked{db: s.db} }

// Park 暂存(覆盖写)。
func (p *sqlParked) Park(ctx context.Context, sessionID, message string) error {
	if sessionID == "" {
		return errors.New("agentstore: 暂存会话 ID 为空")
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO agent_parked (session_id, message, updated_at) VALUES (?, ?, ?)`,
		sessionID, message, time.Now().Unix())
	if err != nil {
		return errors.Wrap(err, "暂存消息失败", "session", sessionID)
	}
	return nil
}

// Parked 取暂存;无记录返回 (\"\", false, nil)。
func (p *sqlParked) Parked(ctx context.Context, sessionID string) (string, bool, error) {
	var message string
	err := p.db.QueryRowContext(ctx,
		`SELECT message FROM agent_parked WHERE session_id = ?`, sessionID).Scan(&message)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, errors.Wrap(err, "读取暂存失败", "session", sessionID)
	}
	return message, true, nil
}

// Clear 清除暂存。
func (p *sqlParked) Clear(ctx context.Context, sessionID string) error {
	_, err := p.db.ExecContext(ctx, `DELETE FROM agent_parked WHERE session_id = ?`, sessionID)
	if err != nil {
		return errors.Wrap(err, "清除暂存失败", "session", sessionID)
	}
	return nil
}

var _ ParkedStore = (*sqlParked)(nil)
