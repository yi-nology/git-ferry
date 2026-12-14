package agentstore

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/goagent-kernel/checkpoint"

	_ "github.com/glebarez/go-sqlite"
)

// TestSnapshotSchemaVersionRoundTrip kernel v0.97 契约:使用版本位的宿主
// 必须逐字保真 Snapshot.SchemaVersion。
func TestSnapshotSchemaVersionRoundTrip(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "snap.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	require.NoError(t, st.SaveIfNewer(ctx, checkpoint.Snapshot{
		RunID: "s-1", Seq: 1, Status: "running", SchemaVersion: 2,
	}))
	got, err := st.Load(ctx, "s-1")
	require.NoError(t, err)
	assert.Equal(t, uint32(2), got.SchemaVersion, "SchemaVersion 必须逐字保真")
	assert.Equal(t, uint64(1), got.Seq)
}

// TestSnapshotSchemaVersionLegacyMigration 旧库(无列)打开后补列,
// 存量行按初版语义(0)解释。
func TestSnapshotSchemaVersionLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE agent_snapshots (
		run_id TEXT PRIMARY KEY,
		seq INTEGER NOT NULL,
		status TEXT NOT NULL DEFAULT '',
		done TEXT NOT NULL DEFAULT '[]',
		fields TEXT NOT NULL DEFAULT '{}',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO agent_snapshots (run_id, seq, status, done, fields, updated_at)
		VALUES ('old', 3, 'running', '[]', '{}', 0)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	st, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	got, err := st.Load(context.Background(), "old")
	require.NoError(t, err)
	assert.Equal(t, uint32(0), got.SchemaVersion, "旧库存量按初版语义")
}
