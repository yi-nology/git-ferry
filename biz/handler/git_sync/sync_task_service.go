package git_sync

import (
	"context"
	"fmt"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"
	"github.com/oekit/pkg/ptrx"
	"github.com/yi-nology/git-ferry/biz/model/sync_task"
	"github.com/yi-nology/git-ferry/internal/converter"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

func TaskList(ctx context.Context, c *app.RequestContext) {
	var req sync_task.ListTasksReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	offset, limit := converter.PageToOffset(req.Page, req.PageSize)
	// status/search 都是**真的过滤条件**:CLI 的 `task +list --status` 与前端
	// 搜索框一直在发它们,而契约里原本没有这两个字段 ⇒ hertz 静默忽略 ⇒
	// 用户拿到全量却以为筛过了(两个字段先后踩过同一个坑)。
	list, total, err := GetSyncService().ListTasksFiltered(ctx, req.RepoKey, req.Status, req.Search, req.ProjectID, offset, limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}

	response.Success(c, &sync_task.ListTasksResp{
		Tasks: converter.ToTaskInfoList(list),
		Total: total,
	})
}

func TaskGet(ctx context.Context, c *app.RequestContext) {
	var req sync_task.GetTaskReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}

	t, err := GetSyncService().GetTask(ctx, req.Key)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, &sync_task.GetTaskResp{Task: converter.ToTaskInfo(t)})
}

func TaskCreate(ctx context.Context, c *app.RequestContext) {
	var req sync_task.CreateTaskReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Name == "" || req.SourceRepoKey == "" || req.TargetRepoKey == "" {
		response.BadRequest(c, "name, sourceRepoKey and targetRepoKey are required")
		return
	}
	projectID, ok := ensureProject(ctx, c, req.ProjectID)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "task", req.Name) {
		return
	}
	// 跨项目引用：目标仓库属于别的项目时，必须对该项目也有写权限，
	// 否则 A 的 operator 可以建任务把内容推进 B。
	if !requireRepoWrite(ctx, c, req.TargetRepoKey, "task", req.Name) {
		return
	}

	t, err := GetSyncService().CreateTask(ctx, &corebridge.CreateTaskRequest{
		ProjectID: projectID,
		Name:      req.Name, SourceRepoKey: req.SourceRepoKey, SourceBranch: req.SourceBranch,
		TargetRepoKey: req.TargetRepoKey, TargetBranch: req.TargetBranch,
		SyncMode: req.SyncMode, Cron: req.Cron, GitTags: req.GitTags,
		GitForce: req.GitForce,
		GitLFS:   req.GitLfs, SyncWiki: req.SyncWiki, GitBundle: req.GitBundle, Submodules: req.Submodules, GitPushPrune: req.GitPushPrune,
		ForcePushPolicy:    ptrx.Deref(req.ForcePushPolicy, ""),
		IncludeBranches:    ptrx.Deref(req.IncludeBranches, ""),
		ExcludeRefPatterns: ptrx.Deref(req.ExcludeRefPatterns, ""),
	})
	if err != nil {
		response.InternalError(c, fmt.Sprintf("create task failed: %v", err))
		return
	}
	recordAudit(ctx, c, "create", "task", t.Key, "创建同步任务 "+t.Name)
	response.Created(c, &sync_task.CreateTaskResp{Task: converter.ToTaskInfo(t)})
}

func TaskUpdate(ctx context.Context, c *app.RequestContext) {
	var req sync_task.UpdateTaskReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}
	existing, err := GetSyncService().GetTask(ctx, req.Key)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, existing.ProjectID, "task", req.Key) {
		return
	}

	// bool 字段在 IDL 里声明为 optional,绑定后为 *bool:nil = 请求未携带该字段 = 不修改。
	// 不能对非 optional 字段取地址(&req.Enabled)——那样指针恒非 nil,
	// core 的 "nil 即不修改" 语义会失效,部分更新会静默把任务禁用、清空所有布尔开关。
	t, err := GetSyncService().UpdateTask(ctx, &corebridge.UpdateTaskRequest{
		Key: req.Key, Name: req.Name, SourceBranch: req.SourceBranch,
		// cron:nil=不修改,空串=清空定时(IDL 里是 optional string)
		TargetBranch: req.TargetBranch, SyncMode: req.SyncMode, Cron: req.Cron,
		Enabled: req.Enabled, GitTags: req.GitTags, GitForce: req.GitForce,
		GitLFS: req.GitLfs, SyncWiki: req.SyncWiki, GitBundle: req.GitBundle, Submodules: req.Submodules, GitPushPrune: req.GitPushPrune,
		// 这三个字段:nil=不修改,**空串=清空**(IDL 里是 optional string)。
		// 之前 Deref 成普通 string ⇒ 空串与"没传"不可区分 ⇒ 一旦设过就再也改不回去。
		ForcePushPolicy:    req.ForcePushPolicy,
		IncludeBranches:    req.IncludeBranches,
		ExcludeRefPatterns: req.ExcludeRefPatterns,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAudit(ctx, c, "update", "task", t.Key, "更新同步任务 "+t.Key)
	response.Success(c, &sync_task.UpdateTaskResp{Task: converter.ToTaskInfo(t)})
}

func TaskDelete(ctx context.Context, c *app.RequestContext) {
	var req sync_task.DeleteTaskReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}
	existing, err := GetSyncService().GetTask(ctx, req.Key)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, existing.ProjectID, "task", req.Key) {
		return
	}
	if err := GetSyncService().DeleteTask(ctx, req.Key); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "delete", "task", req.Key, "删除同步任务 "+req.Key)
	response.NoContent(c)
}

func TaskRun(ctx context.Context, c *app.RequestContext) {
	var req sync_task.RunTaskReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}
	existing, err := GetSyncService().GetTask(ctx, req.Key)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, existing.ProjectID, "task", req.Key) {
		return
	}
	// 目标仓库在别的项目时，执行同样需要那个项目的写权限。
	if !requireRepoWrite(ctx, c, existing.TargetRepoKey, "task", req.Key) {
		return
	}
	// 异步受理:同步执行可能分钟级,HTTP 不等它跑完;校验(存在/启用/并发快速失败)仍同步返回。
	// 真实结果落执行历史,前端靠列表/历史刷新观察。
	if err := GetSyncService().RunTaskAsync(req.Key, corebridge.TriggerManual, nil); err != nil {
		response.FromError(c, err)
		return
	}
	recordAudit(ctx, c, "run", "task", req.Key, "手动触发同步 "+req.Key)
	response.Success(c, &sync_task.RunTaskResp{Success: true, Message: "task started"})
}

func TaskPreview(ctx context.Context, c *app.RequestContext) {
	var req sync_task.PreviewSyncReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.SourceRepoKey == "" || req.TargetRepoKey == "" {
		response.BadRequest(c, "sourceRepoKey and targetRepoKey are required")
		return
	}

	result, err := GetSyncService().PreviewSync(ctx, &corebridge.PreviewSyncRequest{
		SourceRepoKey: req.SourceRepoKey, SourceBranch: req.SourceBranch,
		TargetRepoKey: req.TargetRepoKey, TargetBranch: req.TargetBranch,
	})
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, &sync_task.PreviewSyncResp{
		CanSync: result.CanSync, SourceExists: result.SourceExists,
		TargetExists: result.TargetExists, Message: result.Message,
	})
}

func TaskHistory(ctx context.Context, c *app.RequestContext) {
	var req sync_task.ListHistoryReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// run_id 给了就精确查那一条,task_key 可省(ID 全局唯一);
	// 两者都不给才是无效请求。
	if req.TaskKey == "" && req.RunID <= 0 {
		response.BadRequest(c, "taskKey or runId is required")
		return
	}

	// 精确查单条:之前 CLI 的 `history +detail --run-id` 只能靠"翻页找那条",
	// 服务端没有按 run_id 过滤的能力 ⇒ 翻不到就静默返回空列表。
	if req.RunID > 0 {
		run, err := GetSyncService().GetSyncRunByID(ctx, req.TaskKey, uint(req.RunID))
		if err != nil {
			response.FromError(c, err)
			return
		}
		response.Success(c, &sync_task.ListHistoryResp{
			Runs: converter.ToSyncRunInfoListLight([]*corebridge.SyncRun{run}),
		})
		return
	}

	offset := convert.Str2Int(c.Query("offset"), 0)
	page := corebridge.DefaultPagination(offset, int(req.Limit))
	runs, _, err := GetSyncService().ListHistory(ctx, req.TaskKey, page.Offset, page.Limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}

	// 列表视图用轻量转换器,省略 Details/Steps 减少 90%+ 响应体积
	response.Success(c, &sync_task.ListHistoryResp{Runs: converter.ToSyncRunInfoListLight(runs)})
}

// DeleteHistory 删除单条同步执行历史(失败记录清理用)。
//
// 写守卫(P2a,2026-12-20 安全深扫):run → task → project 归属链 +
// ActionWrite 校验——此前只校验 id>0 即删,readonly(含 OIDC 默认角色)
// 可批量删除任意执行历史;同族 TaskDelete/TaskUpdate/TaskRun 的守卫矩阵
// 唯独漏了这条。
func DeleteHistory(ctx context.Context, c *app.RequestContext) {
	var req sync_task.DeleteHistoryReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID <= 0 {
		response.BadRequest(c, "id is required")
		return
	}

	// 归属链:run.task_key → task.project_id → RequireProject(write)。
	// taskKey 空串 = 按 ID 全局查唯一一条(repo 契约)。
	run, err := GetSyncService().GetSyncRunByID(ctx, "", uint(req.ID))
	if err != nil {
		response.FromError(c, err)
		return
	}
	task, terr := GetSyncService().GetTask(ctx, run.TaskKey)
	if terr != nil {
		response.FromError(c, terr)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, task.ProjectID, "history", strconv.FormatInt(req.ID, 10)) {
		return
	}

	if err := GetSyncService().DeleteHistory(ctx, uint(req.ID)); err != nil {
		response.InternalError(c, err.Error())
		return
	}

	recordAudit(ctx, c, "delete", "history", strconv.FormatInt(req.ID, 10),
		fmt.Sprintf("删除同步历史记录 #%d", req.ID))
	response.Success(c, &sync_task.DeleteHistoryResp{Message: "删除成功"})
}
