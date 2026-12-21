package git_sync

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

type createMigrationReq struct {
	ProjectID        uint     `json:"project_id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	SourcePlatformID uint     `json:"source_platform_id"`
	TargetPlatformID uint     `json:"target_platform_id"`
	MetadataTypes    []string `json:"metadata_types"`
	SeedStrategy     string   `json:"seed_strategy"`
	CallbackURL      string   `json:"callback_url"`
}

// ListMigrations GET /api/v1/migrations
func ListMigrations(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	projectID := migrationQueryUint(c, "project_id")
	offset := migrationQueryInt(c, "offset")
	limit := migrationQueryInt(c, "limit")
	list, total, err := svc.ListMigrationCampaigns(ctx, projectID, offset, limit)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": list, "total": total})
}

// GetMigration GET /api/v1/migration?id=
func GetMigration(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	id := migrationQueryUint(c, "id")
	if id == 0 {
		response.BadRequest(c, "id is required")
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, id)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionRead, camp.ProjectID, "migration", camp.Key) {
		return
	}
	response.Success(c, map[string]any{"campaign": camp})
}

// CreateMigration POST /api/v1/migration/create
func CreateMigration(ctx context.Context, c *app.RequestContext) {
	var req createMigrationReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	callbackURL := strings.TrimSpace(req.CallbackURL)
	if req.Name == "" || req.SourcePlatformID == 0 || req.TargetPlatformID == 0 || callbackURL == "" {
		response.BadRequest(c, "name, source_platform_id, target_platform_id and callback_url are required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	projectID, ok := ensureProject(ctx, c, req.ProjectID)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "migration", req.Name) {
		return
	}
	camp, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID: projectID, Name: req.Name, Description: req.Description,
		SourcePlatformID: req.SourcePlatformID, TargetPlatformID: req.TargetPlatformID,
		MetadataTypes: req.MetadataTypes, SeedStrategy: req.SeedStrategy, CallbackURL: callbackURL,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "create", "migration", camp.Key, "创建搬迁活动 "+camp.Name, "")
	response.Created(c, map[string]any{"campaign": camp})
}

// UpdateMigration POST /api/v1/migration/update
func UpdateMigration(ctx context.Context, c *app.RequestContext) {
	var req struct {
		ID          uint   `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return
	}
	if req.ID == 0 {
		response.BadRequest(c, "id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	updated, err := svc.UpdateMigrationCampaign(ctx, req.ID, &model.UpdateMigrationCampaignRequest{Name: req.Name, Description: req.Description})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "update", "migration", updated.Key, "更新搬迁活动 "+updated.Key, "")
	response.Success(c, map[string]any{"campaign": updated})
}

// AddMigrationRepo POST /api/v1/migration/repo/add
func AddMigrationRepo(ctx context.Context, c *app.RequestContext) {
	var req struct {
		CampaignID    uint   `json:"campaign_id"`
		SourceRepoKey string `json:"source_repo_key"`
		TargetOwner   string `json:"target_owner"`
		TargetName    string `json:"target_name"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return
	}
	if req.CampaignID == 0 || req.SourceRepoKey == "" || req.TargetOwner == "" || req.TargetName == "" {
		response.BadRequest(c, "campaign_id, source_repo_key, target_owner and target_name are required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	// 跨项目引用守卫:只持有活动项目写权限不得把别的项目的仓库拉进搬迁。
	if !requireRepoWrite(ctx, c, req.SourceRepoKey, "migration", camp.Key) {
		return
	}
	mr, err := svc.AddMigrationRepo(ctx, req.CampaignID, &model.AddMigrationRepoRequest{
		SourceRepoKey: req.SourceRepoKey, TargetOwner: req.TargetOwner, TargetName: req.TargetName,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "repo_add", "migration", camp.Key, "添加搬迁仓库对 "+mr.SourceRepoKey, "")
	response.Success(c, map[string]any{"id": mr.ID, "state": mr.State, "target_repo_key": mr.TargetRepoKey})
}

// PrepareMigration POST /api/v1/migration/prepare
func PrepareMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.PrepareMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "prepare", "migration", camp.Key, "执行搬迁 preflight+种子", "")
	response.Success(c, rep)
}

// VerifyMigration POST /api/v1/migration/verify
func VerifyMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.VerifyMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "verify", "migration", camp.Key, "执行搬迁一致性校验 "+camp.Key,
		fmt.Sprintf("passed=%t blocking=%v", rep.Passed, rep.Blocking))
	response.Success(c, rep)
}

// CutoverMigration POST /api/v1/migration/cutover
func CutoverMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.CutoverMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "cutover", "migration", camp.Key, "执行搬迁切换", "")
	response.Success(c, rep)
}

// RollbackMigration POST /api/v1/migration/rollback
func RollbackMigration(ctx context.Context, c *app.RequestContext) {
	var req struct {
		CampaignID uint   `json:"campaign_id"`
		Reason     string `json:"reason"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return
	}
	if req.CampaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		response.BadRequest(c, "reason is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	if err := svc.RollbackMigration(ctx, req.CampaignID, reason); err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "rollback", "migration", camp.Key, "回滚搬迁活动: "+reason, "")
	response.Success(c, map[string]any{"success": true})
}

// ListMigrationRuns GET /api/v1/migration/runs?campaign_id=&repo_id=&offset=&limit=
func ListMigrationRuns(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	campaignID := migrationQueryUint(c, "campaign_id")
	if campaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionRead, camp.ProjectID, "migration", camp.Key) {
		return
	}
	runs, total, err := svc.ListMigrationRuns(ctx, campaignID,
		migrationQueryUint(c, "repo_id"), migrationQueryInt(c, "offset"), migrationQueryInt(c, "limit"))
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": runs, "total": total})
}

// GetMigrationParity GET /api/v1/migration/parity?repo_id=
func GetMigrationParity(ctx context.Context, c *app.RequestContext) {
	repoID := migrationQueryUint(c, "repo_id")
	if repoID == 0 {
		response.BadRequest(c, "repo_id is required")
		return
	}
	svc, repo, _, ok := migrationRepoScope(ctx, c, repoID, authz.ActionRead)
	if !ok {
		return
	}
	rep, err := svc.GetMigrationParity(ctx, repo.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, rep)
}

// migrationActionCampaign 解析 POST body 的 campaign_id 并做项目写权限校验。
func migrationActionCampaign(ctx context.Context, c *app.RequestContext) (*corebridge.Service, *corebridge.MigrationCampaign, bool) {
	var req struct {
		CampaignID uint `json:"campaign_id"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return nil, nil, false
	}
	if req.CampaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return nil, nil, false
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return nil, nil, false
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return nil, nil, false
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return nil, nil, false
	}
	return svc, camp, true
}

func migrationQueryUint(c *app.RequestContext, key string) uint {
	return convert.Str2Uint(c.Query(key), 0)
}

func migrationQueryInt(c *app.RequestContext, key string) int {
	return convert.Str2Int(c.Query(key), 0)
}
