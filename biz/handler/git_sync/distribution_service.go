package git_sync

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/biz/model/ops"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ===== 分发组(壳层 #54;core 数据层 v0.67.0) =====
//
// 组 = 一源多目标的拓扑声明;成员任务仍是普通任务(可独立触发)。
// 本文件只做壳层绑定/响应转换,业务语义全部在 core。

func toCoreTargets(in []ops.DistributionTargetSpecReq) []model.DistributionTargetSpec {
	out := make([]model.DistributionTargetSpec, 0, len(in))
	for _, t := range in {
		out = append(out, model.DistributionTargetSpec{TargetRepoKey: t.TargetRepoKey, Enabled: t.Enabled})
	}
	return out
}

// CreateDistributionGroup POST /api/v1/distribution
func CreateDistributionGroup(ctx context.Context, c *app.RequestContext) {
	var req ops.CreateDistributionGroupReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	res, err := svc.CreateDistributionGroup(ctx, corebridge.CreateDistributionGroupRequest{
		Name:          req.Name,
		Description:   req.Description,
		SourceRepoKey: req.SourceRepoKey,
		SourceBranch:  req.SourceBranch,
		TargetBranch:  req.TargetBranch,
		SyncMode:      req.SyncMode,
		Cron:          req.Cron,
		Targets:       toCoreTargets(req.Targets),
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, res)
}

// ListDistributionGroups GET /api/v1/distribution
func ListDistributionGroups(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	groups, err := svc.ListDistributionGroups(ctx)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, groups)
}

// GetDistributionGroupStatus GET /api/v1/distribution/status?name=
// 组级聚合状态一次返回(#54 验收)。
func GetDistributionGroupStatus(ctx context.Context, c *app.RequestContext) {
	name := c.Query("name")
	if name == "" {
		response.BadRequest(c, "name is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	st, err := svc.GetDistributionGroupStatus(ctx, name)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.Success(c, st)
}

// DeleteDistributionGroup POST /api/v1/distribution/delete
func DeleteDistributionGroup(ctx context.Context, c *app.RequestContext) {
	var req ops.DistributionGroupOpReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	unbound, err := svc.DeleteDistributionGroup(ctx, req.Name)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, map[string]any{"status": "ok", "unbound": unbound})
}

// AddDistributionTarget POST /api/v1/distribution/target
func AddDistributionTarget(ctx context.Context, c *app.RequestContext) {
	var req ops.AddDistributionTargetReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	member, err := svc.AddDistributionTarget(ctx, req.Name, model.DistributionTargetSpec{
		TargetRepoKey: req.TargetRepoKey,
		Enabled:       req.Enabled,
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, member)
}
