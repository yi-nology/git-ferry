package git_sync

import (
	"context"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"
	"github.com/oekit/pkg/stringx"
	"github.com/yi-nology/git-ferry/biz/model/webhook"
	"github.com/yi-nology/git-ferry/internal/converter"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

func RuleList(ctx context.Context, c *app.RequestContext) {
	var req webhook.ListRulesReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.RepoKey == "" {
		response.BadRequest(c, "repoKey is required")
		return
	}

	list, err := GetSyncService().ListRules(ctx, req.RepoKey)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, &webhook.ListRulesResp{Rules: converter.ToRuleInfoList(list)})
}

func RuleGet(ctx context.Context, c *app.RequestContext) {
	var req webhook.GetRuleReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID <= 0 {
		response.BadRequest(c, "id is required")
		return
	}
	r, err := GetSyncService().GetRule(ctx, uint(req.ID))
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, &webhook.GetRuleResp{Rule: converter.ToRuleInfo(r)})
}

func RuleCreate(ctx context.Context, c *app.RequestContext) {
	var req webhook.CreateRuleReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Name == "" || req.RepoKey == "" {
		response.BadRequest(c, "name and repoKey are required")
		return
	}
	projectID, ok := projectIDForRepo(ctx, c, req.RepoKey)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "webhook-rule", req.Name) {
		return
	}

	taskKeys := stringx.SplitCSVNonEmpty(req.SyncTaskKeys)
	// 规则关联的任务若是别的项目，必须对该项目也有写权限，
	// 否则 A 的规则可以借 webhook 触发 B 的任务。
	if !requireTaskKeysWrite(ctx, c, taskKeys) {
		return
	}

	r, err := GetSyncService().CreateRule(ctx, &corebridge.CreateRuleRequest{
		ProjectID: projectID,
		Name:      req.Name, RepoKey: req.RepoKey, EventType: req.EventType,
		BranchPattern: req.BranchPattern, Action: req.Action,
		// 指针透传:nil=用默认值,显式 false/0=调用方的明确意图。
		TaskKeys: taskKeys, MinInterval: int32PtrToInt(req.MinInterval),
		Enabled: req.Enabled, Description: req.Description,
	})
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "create", "rule", r.Name, "创建 webhook 规则 "+r.Name)
	response.Created(c, &webhook.CreateRuleResp{Rule: converter.ToRuleInfo(r)})
}

func RuleUpdate(ctx context.Context, c *app.RequestContext) {
	var req webhook.UpdateRuleReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID <= 0 {
		response.BadRequest(c, "id is required")
		return
	}
	projectID, ok := projectIDForRule(ctx, c, uint(req.ID))
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "webhook-rule", strconv.FormatUint(uint64(req.ID), 10)) {
		return
	}

	taskKeys := stringx.SplitCSVNonEmpty(req.SyncTaskKeys)
	if !requireTaskKeysWrite(ctx, c, taskKeys) {
		return
	}

	r, err := GetSyncService().UpdateRule(ctx, &corebridge.UpdateRuleRequest{
		ID: uint(req.ID), Name: req.Name, EventType: req.EventType,
		// 指针透传:nil=**不修改**。以前是无条件回写 ⇒ 局部更新
		// (只带 id+enabled,例如前端在列表里切启用开关)会把分支模式清空
		// ⇒ 规则悄悄从"只跟 main"放宽成"任何分支都触发"。
		BranchPattern: req.BranchPattern, Action: req.Action,
		TaskKeys: taskKeys, MinInterval: int32PtrToInt(req.MinInterval),
		Enabled: req.Enabled, Description: req.Description,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAudit(ctx, c, "update", "rule", r.Name, "更新 webhook 规则 "+r.Name)
	response.Success(c, &webhook.UpdateRuleResp{Rule: converter.ToRuleInfo(r)})
}

func RuleDelete(ctx context.Context, c *app.RequestContext) {
	var req webhook.DeleteRuleReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID <= 0 {
		response.BadRequest(c, "id is required")
		return
	}
	projectID, ok := projectIDForRule(ctx, c, uint(req.ID))
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "webhook-rule", strconv.FormatUint(uint64(req.ID), 10)) {
		return
	}
	if err := GetSyncService().DeleteRule(ctx, uint(req.ID)); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "delete", "rule", strconv.FormatUint(uint64(req.ID), 10), "删除 webhook 规则 #"+strconv.FormatUint(uint64(req.ID), 10))
	response.NoContent(c)
}

func ListEvents(ctx context.Context, c *app.RequestContext) {
	var req webhook.ListEventsReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.RepoKey == "" {
		response.BadRequest(c, "repoKey is required")
		return
	}

	offset := convert.Str2Int(c.Query("offset"), 0)
	page := corebridge.DefaultPagination(offset, int(req.Limit))
	events, total, err := GetSyncService().ListEvents(ctx, req.RepoKey, page.Offset, page.Limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}

	response.Paginated(c, converter.ToEventInfoList(events), total, page.Offset/page.Limit+1, page.Limit)
}

func RetryEvent(ctx context.Context, c *app.RequestContext) {
	var req webhook.RetryEventReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID <= 0 {
		response.BadRequest(c, "id is required")
		return
	}
	projectID, ok := projectIDForEvent(ctx, c, uint(req.ID))
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "webhook-event", strconv.FormatUint(uint64(req.ID), 10)) {
		return
	}
	if err := GetSyncService().RetryEvent(ctx, uint(req.ID)); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "retry", "event", strconv.FormatUint(uint64(req.ID), 10), "重试 webhook 事件 #"+strconv.FormatUint(uint64(req.ID), 10))
	response.Success(c, &webhook.RetryEventResp{Success: true, Message: "event retried"})
}

// RegisterPlatformWebhook 在平台侧为仓库注册 Webhook。
// @router /api/v1/webhook/platform/register [POST]
func RegisterPlatformWebhook(ctx context.Context, c *app.RequestContext) {
	var req webhook.RegisterPlatformWebhookReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.RepoKey == "" || req.CallbackUrl == "" {
		response.BadRequest(c, "repo_key and callback_url are required")
		return
	}
	// callback_url/secret 由调用方给,必须先验仓库项目归属(照抄 RuleCreate 模式):
	// 路由层 ProjectWriteGuard 只挡"完全无写权限"的角色,项目级判定在这里。
	projectID, ok := projectIDForRepo(ctx, c, req.RepoKey)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "platform-webhook", req.RepoKey) {
		return
	}

	wh, err := GetSyncService().RegisterPlatformWebhook(ctx, req.RepoKey, req.CallbackUrl, req.Secret, req.Events)
	if err != nil {
		response.FromError(c, err)
		return
	}

	recordAudit(ctx, c, "create", "platform_webhook", req.RepoKey, "为仓库 "+req.RepoKey+" 注册平台 Webhook #"+strconv.FormatInt(wh.ID, 10))
	response.Created(c, &webhook.RegisterPlatformWebhookResp{
		Webhook: &webhook.PlatformWebhookInfo{ID: wh.ID, URL: wh.URL, Events: wh.Events},
	})
}

// ListPlatformWebhooks 列出平台侧已注册的 Webhook。
// @router /api/v1/webhook/platform/list [GET]
func ListPlatformWebhooks(ctx context.Context, c *app.RequestContext) {
	var req webhook.ListPlatformWebhooksReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.RepoKey == "" {
		response.BadRequest(c, "repo_key is required")
		return
	}

	webhooks, err := GetSyncService().ListPlatformWebhooks(ctx, req.RepoKey)
	if err != nil {
		response.FromError(c, err)
		return
	}

	list := make([]*webhook.PlatformWebhookInfo, 0, len(webhooks))
	for _, wh := range webhooks {
		list = append(list, &webhook.PlatformWebhookInfo{ID: wh.ID, URL: wh.URL, Events: wh.Events})
	}
	response.Success(c, &webhook.ListPlatformWebhooksResp{Webhooks: list})
}

// DeletePlatformWebhook 删除平台侧的 Webhook。
// @router /api/v1/webhook/platform/delete [POST]
func DeletePlatformWebhook(ctx context.Context, c *app.RequestContext) {
	var req webhook.DeletePlatformWebhookReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.RepoKey == "" || req.WebhookId <= 0 {
		response.BadRequest(c, "repo_key and webhook_id are required")
		return
	}
	// 同 register:删错仓库的 webhook 会静默切断触发链,项目归属必须验。
	projectID, ok := projectIDForRepo(ctx, c, req.RepoKey)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "platform-webhook", req.RepoKey) {
		return
	}

	if err := GetSyncService().DeletePlatformWebhook(ctx, req.RepoKey, req.WebhookId); err != nil {
		response.FromError(c, err)
		return
	}

	recordAudit(ctx, c, "delete", "platform_webhook", req.RepoKey, "删除仓库 "+req.RepoKey+" 的平台 Webhook #"+strconv.FormatInt(req.WebhookId, 10))
	response.NoContent(c)
}

// int32PtrToInt 把 IDL 的 *int32 转成 core 的 *int(nil 保持 nil)。
func int32PtrToInt(p *int32) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}
