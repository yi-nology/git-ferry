package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/oekit/concurrency/async"
)

// resultBudget 超过该长度的工具输出落盘,只回预览。
const resultBudget = 24 * 1024

// persistDirTTL 落盘文件的保留时长:对齐 agentstore janitor 的 7 天口径。
// 落盘只为"当轮会话看全文",没有跨周回放场景 —— 不清理的话目录无界增长
// (每次超限输出一个文件,本包旧实现永不删除,磁盘慢性泄漏)。
const persistDirTTL = 7 * 24 * time.Hour

// persistDir 落盘目录(空=不持久化,只截断)。
var persistDir string

// persistJanitorOnce janitor 每进程只起一次(SetPersistDir 可被重复调用:
// 构建器重跑/设置热更)。
var persistJanitorOnce sync.Once

// SetPersistDir 设置工具大输出落盘目录,并按需启动按 mtime 的 TTL janitor。
func SetPersistDir(dir string) {
	persistDir = dir
	persistJanitorOnce.Do(func() {
		async.GoSafe(func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				cleanPersistDir(persistDir, persistDirTTL)
			}
		})
	})
}

// cleanPersistDir 删除目录里 mtime 早于 ttl 的落盘文件。
// 目录不存在/为空都静默返回(janitor 是尽力而为的后台清理)。
func cleanPersistDir(dir string, ttl time.Duration) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-ttl)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// persistResult 处理工具返回:超长则落盘并回预览信封(借鉴 zcode persisted-output)。
func persistResult(toolName, out string) string {
	if len(out) <= resultBudget {
		return out
	}
	if persistDir == "" {
		return out[:resultBudget] + "\n...(已截断)"
	}
	if err := os.MkdirAll(persistDir, 0o750); err != nil {
		return out[:resultBudget] + "\n...(已截断,持久化失败)"
	}
	name := fmt.Sprintf("%s-%d.json", toolName, time.Now().UnixNano())
	path := filepath.Join(persistDir, name)
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		return out[:resultBudget] + "\n...(已截断,持久化失败)"
	}
	preview := out
	const previewChars = 2000
	if len(preview) > previewChars {
		preview = preview[:previewChars] + "\n..."
	}
	return fmt.Sprintf(
		"<persisted-output>\nOutput too large (%d bytes). Full output saved to: %s\n\nPreview (first %d):\n%s\n</persisted-output>",
		len(out), path, previewChars, preview)
}
