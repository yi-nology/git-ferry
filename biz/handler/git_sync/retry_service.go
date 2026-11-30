package git_sync

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/ptrx"
	"github.com/yi-nology/git-ferry/biz/model/ops"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ===== 失败补偿:手动/批量重试 =====

// RetryRun 手动重试一条失败执行:取 run 的 task_key 再触发一次同步。
// 只允许重试 failed 状态,避免把成功任务误触发。
func RetryRun(ctx context.Context, c *app.RequestContext) {
	var req ops.RetryRunReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if uint(req.RunId) == 0 {
		response.BadRequest(c, "run_id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	run, taskKey, err := findRunByID(ctx, svc, uint(req.RunId))
	if err != nil {
		response.FromError(c, err)
		return
	}
	if run.Status != "failed" {
		response.BadRequest(c, fmt.Sprintf("only failed runs can be retried, got status %q", run.Status))
		return
	}
	if err := svc.RunTaskAsync(taskKey, "manual_retry", nil); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "retry", "sync_run", fmt.Sprint(uint(req.RunId)), "手动重试同步 "+taskKey)
	response.Success(c, map[string]any{
		"success":  true,
		"message":  "retry started",
		"task_key": taskKey,
	})
}

// BatchRetryFailed 扫描最近失败执行并批量重跑(返回将要/已重试列表)。
func BatchRetryFailed(ctx context.Context, c *app.RequestContext) {
	var req ops.BatchRetryReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	limit := int(req.Limit)
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	failed, err := collectRecentFailedRuns(ctx, svc, ptrx.Deref(req.TaskKey, ""), limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	retried := make([]map[string]any, 0, len(failed))
	skipped := 0
	for _, item := range failed {
		if err := svc.RunTaskAsync(item.TaskKey, "batch_retry", nil); err != nil {
			skipped++
			logger.Warn("batch retry skip", "task", item.TaskKey, "error", err)
			continue
		}
		retried = append(retried, map[string]any{
			"run_id":   item.RunID,
			"task_key": item.TaskKey,
		})
	}
	recordAudit(ctx, c, "batch_retry", "sync_run", ptrx.Deref(req.TaskKey, ""),
		fmt.Sprintf("批量重试 %d 条失败执行", len(retried)))
	response.Success(c, map[string]any{
		"success":   true,
		"retried":   retried,
		"skipped":   skipped,
		"candidate": len(failed),
	})
}

// failedRun 失败执行摘要(重试/概览共用)。
//
// 字段必须导出并带 json tag:未导出字段 encoding/json 会全部丢弃,
// 序列化成 {} ⇒ 概览表渲染空行、前端拿不到 run_id 无法重试。
type failedRun struct {
	RunID    uint      `json:"run_id"`
	TaskKey  string    `json:"task_key"`
	ErrorMsg string    `json:"error_msg"`
	ErrType  string    `json:"err_type"`
	EndAt    time.Time `json:"end_at"`
}

// findRunByID 按 run_id 精确查询(core 已提供单条查询)。
// 之前靠「最多 500 个任务 × 每任务 50 条历史」扫描:老 run/任务排在
// 500 名之后会被误报 404,且每个任务都要一次列表查询。
func findRunByID(ctx context.Context, svc *corebridge.Service, runID uint) (*corebridge.SyncRun, string, error) {
	run, err := svc.GetSyncRunByID(ctx, "", runID)
	if err != nil {
		return nil, "", err
	}
	return run, run.TaskKey, nil
}

func collectRecentFailedRuns(ctx context.Context, svc *corebridge.Service, taskKey string, limit int) ([]failedRun, error) {
	// taskKey 分支必须按任务查 —— 旧实现把它当 repoKey 传给 ListTasks,
	// 用任务 key 过滤仓库永远匹配不到,批量重试恒为空。
	if taskKey != "" {
		t, err := svc.GetTask(ctx, taskKey)
		if err != nil {
			return nil, err
		}
		runs, _, err := svc.ListHistory(ctx, t.Key, 0, limit)
		if err != nil {
			return nil, err
		}
		return appendFailedRuns(nil, t.Key, runs, limit), nil
	}

	var out []failedRun
	const pageSize = 50
	offset := 0
	for page := 0; page < 10 && len(out) < limit; page++ {
		tasks, total, err := svc.ListTasks(ctx, "", offset, pageSize)
		if err != nil {
			return out, err
		}
		for _, t := range tasks {
			runs, _, err := svc.ListHistory(ctx, t.Key, 0, 10)
			if err != nil {
				logger.Warn("collect failed runs: list history failed", "task", t.Key, "error", err)
				continue
			}
			out = appendFailedRuns(out, t.Key, runs, limit)
			if len(out) >= limit {
				return out, nil
			}
		}
		offset += len(tasks)
		if len(tasks) == 0 || int64(offset) >= total {
			break
		}
	}
	return out, nil
}

func appendFailedRuns(out []failedRun, taskKey string, runs []*corebridge.SyncRun, limit int) []failedRun {
	for _, r := range runs {
		if len(out) >= limit {
			return out
		}
		if r.Status != "failed" {
			continue
		}
		end := time.Now()
		if r.EndTime != nil {
			end = *r.EndTime
		}
		out = append(out, failedRun{
			RunID: r.ID, TaskKey: taskKey,
			ErrorMsg: r.ErrorMessage, ErrType: r.ErrorType, EndAt: end,
		})
	}
	return out
}
