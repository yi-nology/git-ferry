package git_sync

import (
	"context"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"
	"github.com/oekit/pkg/ptrx"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/biz/model/ops"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

func itoa32(n int) string { return strconv.Itoa(n) }

// ===== 统一策略引擎管理面(#61;core #60 方法透出,引擎语义单源) =====
//
// RBAC 管「谁能调 API」,策略管「操作此刻的条件」——写路径挂 WriteGuard
// (admin),operator 入审计哈希链(ResourceType=policy)。

// ListPolicyScopes GET /api/v1/ops/policy-scopes
func ListPolicyScopes(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	sets, err := svc.ListPolicyScopes(ctx)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, sets)
}

// UpsertPolicyScope POST /api/v1/ops/policy-scopes
func UpsertPolicyScope(ctx context.Context, c *app.RequestContext) {
	var req ops.PolicyScopeUpsertReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	rules := make([]model.PolicyRule, 0, len(req.Rules))
	for _, r := range req.Rules {
		rules = append(rules, model.PolicyRule{Action: r.Action, Effect: r.Effect, Reason: r.Reason})
	}
	version, err := svc.UpsertPolicyScope(ctx, req.Scope, rules, GetAuthUser(c))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAudit(ctx, c, "update", "policy", req.Scope, "策略更新 "+req.Scope+" → v"+itoa32(version))
	response.Success(c, map[string]any{"scope": req.Scope, "version": version})
}

// DeletePolicyScope POST /api/v1/ops/policy-scopes/delete
func DeletePolicyScope(ctx context.Context, c *app.RequestContext) {
	var req ops.PolicyScopeOpReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	if err := svc.DeletePolicyScope(ctx, req.Scope, GetAuthUser(c)); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAudit(ctx, c, "delete", "policy", req.Scope, "策略删除 "+req.Scope)
	response.Success(c, map[string]string{"status": "ok"})
}

// ListPolicyEvaluations GET /api/v1/ops/policy-evaluations?domain=&decision=&limit=
// 评估留痕审计表(谁在何时以什么策略版本被拒/放行/需审批)。
func ListPolicyEvaluations(ctx context.Context, c *app.RequestContext) {
	domain := c.Query("domain")
	decision := c.Query("decision")
	limit := convert.Str2Int(c.Query("limit"), 100)
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	evs, err := svc.ListPolicyEvaluations(ctx, domain, decision, limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, evs)
}

// PreviewPolicy 评估预览(不落操作的干跑):返回决策与继承链痕迹。
// 治理页编辑规则时的「试算」入口。
func PreviewPolicy(ctx context.Context, c *app.RequestContext) {
	var req ops.PolicyPreviewReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	res, err := svc.EvaluatePolicy(ctx, corebridge.PolicySubject{
		Domain:      req.Domain,
		Action:      req.Action,
		TaskKey:     req.TaskKey,
		PlatformKey: req.PlatformKey,
		Operator:    GetAuthUser(c) + " (preview)",
	})
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, res)
}

// ===== 投递闭环运维面(#63;core DeliveryHealth/Reset 透出) =====

// DeliveryHealth GET /api/v1/ops/deliveries/health
func DeliveryHealth(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	pending, exhausted, stalled, err := svc.DeliveryHealth()
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, map[string]any{
		"pending":   pending,
		"exhausted": exhausted,
		"stalled":   stalled,
	})
}

// ResetExhaustedDeliveries POST /api/v1/ops/deliveries/reset-exhausted
func ResetExhaustedDeliveries(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	reset, err := svc.ResetExhaustedDeliveries()
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAudit(ctx, c, "update", "delivery", "exhausted", "人工处置重置超预算投递 "+itoa32(int(reset))+" 条")
	response.Success(c, map[string]any{"status": "ok", "reset": reset})
}

// SetDrillScheduleEnabled POST /api/v1/ops/dr-schedules/set-enabled(#64)
func SetDrillScheduleEnabled(ctx context.Context, c *app.RequestContext) {
	var req ops.DrillScheduleEnableReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	if err := svc.SetDrillScheduleEnabled(ctx, ptrx.Deref(req.TaskKey, ""), req.Enabled); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, map[string]string{"status": "ok"})
}

// ===== 尝试历史(#64;core ListRunAttempts 透出,依赖 core v0.67.2) =====

// RunAttempts GET /api/v1/sync/run/attempts?run_id=
func RunAttempts(ctx context.Context, c *app.RequestContext) {
	runID := convert.Str2Int64(c.Query("run_id"), 0)
	if runID <= 0 {
		response.BadRequest(c, "run_id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	attempts, err := svc.ListRunAttempts(ctx, uint(runID))
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, attempts)
}

// TaskAttempts GET /api/v1/ops/task-attempts?task=&limit=
// 按任务聚合尝试历史(TD-9):作业本体清理后仍可查(毒丸 run_id 为空也能查)。
func TaskAttempts(ctx context.Context, c *app.RequestContext) {
	taskKey := c.Query("task")
	if taskKey == "" {
		response.BadRequest(c, "task is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	limit := convert.Str2Int(c.Query("limit"), 0)
	attempts, err := svc.ListTaskAttempts(ctx, taskKey, limit)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, attempts)
}
