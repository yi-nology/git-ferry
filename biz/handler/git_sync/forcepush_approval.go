package git_sync

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/errors"

	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
	coreservice "github.com/yi-nology/git-ferry-core/service"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// force-push 审批（gitea-mirror block-and-approve 模式）：
// force_push_policy=block 时，目标分歧触发的覆盖请求进入 pending 列表，
// Admin 一次性放行后允许本次 force。
// 存储与放行判定在 core Service.ForcePushApprovals()（<backup_dir>/force-push-approvals.json）；
// 执行器的回调默认就是该存储，壳只提供 HTTP 端点与操作者身份。

// ListForcePushApprovals GET /api/v1/ops/force-push-approvals
func ListForcePushApprovals(_ context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	st := svc.ForcePushApprovals()
	list := st.List()
	response.Success(c, map[string]any{"items": list, "total": len(list), "pending": st.PendingCount()})
}

// RequestForcePushApproval POST /api/v1/ops/force-push-approvals
// 产生一条 pending 审批（同步引擎/前端在 block 策略触发时调用）。
func RequestForcePushApproval(ctx context.Context, c *app.RequestContext) {
	var req struct {
		TaskKey string `json:"task_key"`
		Branch  string `json:"branch"`
		Reason  string `json:"reason"`
		// TargetRef 目标分支当前的 HEAD SHA。
		//
		// 放行会**绑定**到这个状态:目标侧此后若又变了,旧放行不再适用,
		// 必须重新审批。手工申请时带上它(同步引擎自动申请时自带)。
		TargetRef string `json:"target_ref"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.TaskKey == "" {
		response.BadRequest(c, "task_key is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	item, err := svc.ForcePushApprovals().Request(req.TaskKey, req.Branch, req.Reason, req.TargetRef, actorName(c))
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "force_push_request", "task", req.TaskKey, "强制推送审批申请 "+req.Branch)
	response.Created(c, item)
}

// ApproveForcePush POST /api/v1/ops/force-push-approvals/approve
// Admin 一次性放行指定审批。
func ApproveForcePush(ctx context.Context, c *app.RequestContext) {
	var req struct {
		ID string `json:"id"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID == "" {
		response.BadRequest(c, "id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	found, err := svc.ForcePushApprovals().Approve(req.ID, actorName(c))
	if errors.Is(err, coreservice.ErrForcePushSelfApproval) {
		response.Biz(c, response.NewBizError(403,
			"forbidden: 申请人不能批准自己的强推申请（职责分离）"))
		return
	}
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	if !found {
		response.NotFound(c, "approval not found")
		return
	}
	recordAudit(ctx, c, "force_push_approve", "task", req.ID, "放行强制推送 "+req.ID)
	response.Success(c, map[string]any{"approved": true, "id": req.ID})
}

// actorName 从已认证主体取操作者；无主体时回退旧行为。
//
// 审计/职责分离必须用真实身份：只保留 API Key 前 8 位无法判断
// 「申请人是否就是批准人」—— 用 principal 的 显示名@用户名 才有意义。
func actorName(c *app.RequestContext) string {
	if p := PrincipalFromRequest(c); p.Actor() != "" {
		return p.Actor()
	}
	if v := string(c.GetHeader("X-API-Key")); v != "" {
		return "apikey:" + strutil.SanitizePathToken(v[:min(8, len(v))])
	}
	return "admin"
}

// RevokeForcePush POST /api/v1/ops/force-push-approvals/revoke
// Admin 撤销一条放行（放行不再生效）。
//
// 没有撤销口子时，唯一能"取消"授权的办法是等它被用掉 ——
// 而那恰恰是最不该覆盖目标侧独有提交的时刻。
func RevokeForcePush(ctx context.Context, c *app.RequestContext) {
	var req struct {
		ID string `json:"id"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ID == "" {
		response.BadRequest(c, "id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	found, err := svc.ForcePushApprovals().Revoke(req.ID, actorName(c))
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	if !found {
		response.NotFound(c, "approval not found")
		return
	}
	recordAudit(ctx, c, "force_push_revoke", "task", req.ID, "撤销强推放行 "+req.ID)
	response.Success(c, map[string]any{"revoked": true, "id": req.ID})
}
