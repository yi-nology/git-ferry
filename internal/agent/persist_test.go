package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPersistResult_SmallPassThrough(t *testing.T) {
	SetPersistDir(t.TempDir())
	out := persistResult("list", "short")
	assert.Equal(t, "short", out)
}

func TestPersistResult_LargePersists(t *testing.T) {
	dir := t.TempDir()
	SetPersistDir(dir)
	big := strings.Repeat("x", resultBudget+100)
	out := persistResult("list", big)
	assert.Contains(t, out, "<persisted-output>")
	assert.Contains(t, out, "saved to:")
	// 文件存在
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	_, err = os.Stat(filepath.Join(dir, entries[0].Name()))
	require.NoError(t, err)
}

// TestCleanPersistDir janitor 只删超龄文件:按 mtime 清理,TTL 内的留下,
// 目录不存在静默返回(后台清理尽力而为)。
func TestCleanPersistDir(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "tool-fresh.json")
	stale := filepath.Join(dir, "tool-stale.json")
	require.NoError(t, os.WriteFile(fresh, []byte("f"), 0o600))
	require.NoError(t, os.WriteFile(stale, []byte("s"), 0o600))
	old := time.Now().Add(-8 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))

	cleanPersistDir(dir, 7*24*time.Hour)

	_, err := os.Stat(stale)
	require.True(t, os.IsNotExist(err), "超龄文件必须被删除")
	_, err = os.Stat(fresh)
	require.NoError(t, err, "TTL 内的文件保留")

	// 目录不存在:静默返回,不 panic
	cleanPersistDir(filepath.Join(dir, "missing"), time.Hour)
}
