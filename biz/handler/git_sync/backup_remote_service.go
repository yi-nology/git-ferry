package git_sync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/pathx"

	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// PushBackup POST /api/v1/ops/push-backup
// 把任务 workdir 中的 mirror 推到额外备份远端（github/gitlab 任意 git remote）。
// 不改写 module 身份，纯备份副本；force 按 --force 与任务策略由调用方控制。
func PushBackup(ctx context.Context, c *app.RequestContext) {
	var req struct {
		TaskKey string `json:"task_key"`
		Remote  string `json:"remote"`  // https://github.com/org/repo.git 或 git@...
		RefSpec string `json:"refspec"` // 默认全部: refs/heads/*:refs/heads/*
		Force   bool   `json:"force"`
		DryRun  bool   `json:"dry_run"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.TaskKey == "" || strings.TrimSpace(req.Remote) == "" {
		response.BadRequest(c, "task_key and remote are required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	task, err := svc.GetTask(ctx, req.TaskKey)
	if err != nil {
		response.FromError(c, err)
		return
	}

	// 必须是**仓库目录**(<tempDir>/<taskKey>/repo),不是父目录 ——
	// 父目录不是 git 仓库,gitbackend 会报 "repository does not exist"。
	workDir := svc.GetRepoDir(req.TaskKey)
	if _, err := os.Stat(workDir); err != nil {
		response.BadRequest(c, "workdir missing (run the task first): "+workDir)
		return
	}
	refspec := req.RefSpec
	if refspec == "" {
		refspec = "+refs/heads/*:refs/heads/*"
	}
	if req.DryRun {
		response.Success(c, map[string]any{
			"dry_run":  true,
			"task_key": req.TaskKey,
			"workdir":  workDir,
			"remote":   req.Remote,
			"refspec":  refspec,
			"force":    req.Force,
		})
		return
	}

	// push 到备份远端(workdir 即 mirror 工作区)：凭证/临时 remote/退避重试由
	// core PushTaskBackup 经 gitbackend 处理(原裸 exec git push 无凭证,https 私有仓必败)。
	out, err := svc.PushTaskBackup(ctx, task, workDir, req.Remote, refspec,
		req.Force || strings.HasPrefix(refspec, "+"))
	if err != nil {
		response.InternalError(c, fmt.Sprintf("push backup failed: %v", err))
		return
	}
	recordAudit(ctx, c, "push_backup", "task", req.TaskKey, "备份推送 → "+req.Remote)
	response.Success(c, map[string]any{
		"success":  true,
		"task_key": req.TaskKey,
		"remote":   req.Remote,
		"refspec":  refspec,
		"output":   strutil.TruncateRunes(out, 2000),
	})
}

// taskKeyToken task_key 的合法形态:扁平 token(单层目录名)——workdir 按
// task_key 一级展开,含路径分隔符/`..`/绝对路径的取值会把 root 带出
// TempDir(P1,2026-12-20 安全深扫:`..%2F..` 构成任意文件读取;后续对
// path 参数的清洗只约束 rel,约束对象错误)。
var taskKeyToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// RepoFiles GET /api/v1/ops/repo-files?task_key=&path=
// 只读浏览任务 workdir 中的文件/目录（救援用）。path 相对 workdir，禁止 ..。
func RepoFiles(ctx context.Context, c *app.RequestContext) {
	taskKey := c.Query("task_key")
	if taskKey == "" {
		response.BadRequest(c, "task_key is required")
		return
	}
	if !taskKeyToken.MatchString(taskKey) {
		response.BadRequest(c, "task_key must be a flat task token")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	root := svc.GetTempDir(taskKey)
	if _, err := os.Stat(root); err != nil {
		response.NotFound(c, "workdir missing (not synced yet)")
		return
	}
	rel := c.Query("path")
	if rel == "" {
		rel = "."
	}
	// pathx.SanitizeRelStrict:显式 ".." 段一律拒绝,并额外拒绝绝对路径、Windows 盘符与 UNC
	// (原实现在 Linux 上这些全部漏过)。返回 "/" 分隔路径,拼接前转回平台分隔符。
	cleaned, ok := pathx.SanitizeRelStrict(rel)
	if !ok {
		// 清洗后为空 = 指向 workdir 根目录本身("." / "./" 等):按原行为单独放行。
		// 含 ".." 的路径不是根目录指针,一律拒绝。
		if filepath.Clean(rel) == "." && !strings.Contains(rel, "..") {
			cleaned = "."
		} else {
			response.BadRequest(c, "path must be relative and without ..")
			return
		}
	}
	full := filepath.Join(root, filepath.FromSlash(cleaned))
	// 双保险：解析后必须仍在 root 下
	if absRoot, err := filepath.Abs(root); err == nil {
		if absFull, err2 := filepath.Abs(full); err2 == nil && !strings.HasPrefix(absFull, absRoot) {
			response.BadRequest(c, "path escapes workdir")
			return
		}
	}
	info, err := os.Stat(full)
	if err != nil {
		response.NotFound(c, "not found")
		return
	}
	if !info.IsDir() {
		// 单文件：返回元数据 + 前 4KB 预览
		b, rerr := os.ReadFile(full) //nolint:gosec // 路径已限定在 workdir
		if rerr != nil {
			response.InternalError(c, rerr.Error())
			return
		}
		preview := b
		if len(preview) > 4096 {
			preview = preview[:4096]
		}
		response.Success(c, map[string]any{
			"type":    "file",
			"path":    rel,
			"size":    info.Size(),
			"preview": string(preview),
		})
		return
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	type item struct {
		Name  string `json:"name"`
		IsDir bool   `json:"is_dir"`
		Size  int64  `json:"size"`
	}
	items := make([]item, 0, len(entries))
	for i := range entries {
		e := entries[i]
		size := int64(0)
		if !e.IsDir() {
			if fi, err := e.Info(); err == nil {
				size = fi.Size()
			}
		}
		items = append(items, item{Name: e.Name(), IsDir: e.IsDir(), Size: size})
	}
	response.Success(c, map[string]any{
		"type":  "dir",
		"path":  rel,
		"task":  taskKey,
		"items": items,
	})
}
