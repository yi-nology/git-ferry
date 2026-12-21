package git_sync

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ListMigrationRepos GET /api/v1/migration/repos?campaign_id=
// 列出活动下的仓库对;项目归属按活动所属项目做读权限校验。
func ListMigrationRepos(ctx context.Context, c *app.RequestContext) {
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
	repos, err := svc.ListMigrationRepos(ctx, campaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": repos, "total": int64(len(repos))})
}

// ListMigrationWaivers GET /api/v1/migration/waivers?repo_id=
// 列出仓库对的奇偶校验豁免项;经 MigrationRepo -> 所属活动做项目读权限校验。
func ListMigrationWaivers(ctx context.Context, c *app.RequestContext) {
	repoID := migrationQueryUint(c, "repo_id")
	if repoID == 0 {
		response.BadRequest(c, "repo_id is required")
		return
	}
	svc, repo, _, ok := migrationRepoScope(ctx, c, repoID, authz.ActionRead)
	if !ok {
		return
	}
	list, err := svc.ListMigrationWaivers(ctx, repo.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": list, "total": int64(len(list))})
}

// AddMigrationWaiver POST /api/v1/migration/waiver
// 登记/刷新仓库对的奇偶校验豁免项(写权限 + 审计)。
func AddMigrationWaiver(ctx context.Context, c *app.RequestContext) {
	var req struct {
		RepoID   uint   `json:"repo_id"`
		Category string `json:"category"`
		Key      string `json:"key"`
		Reason   string `json:"reason"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return
	}
	if req.RepoID == 0 || strings.TrimSpace(req.Category) == "" ||
		strings.TrimSpace(req.Key) == "" || strings.TrimSpace(req.Reason) == "" {
		response.BadRequest(c, "repo_id, category, key and reason are required")
		return
	}
	svc, repo, camp, ok := migrationRepoScope(ctx, c, req.RepoID, authz.ActionWrite)
	if !ok {
		return
	}
	waivedBy := PrincipalFromRequest(c).Username
	if waivedBy == "" {
		waivedBy = PrincipalFromRequest(c).Actor()
	}
	if waivedBy == "" {
		waivedBy = "admin"
	}
	w, err := svc.AddMigrationWaiver(ctx, repo.ID, req.Category, req.Key, req.Reason, waivedBy)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "waiver_add", "migration", camp.Key,
		"登记搬迁豁免 "+w.Category+":"+w.Key,
		fmt.Sprintf("repo_id=%d reason=%s", repo.ID, w.Reason))
	response.Success(c, map[string]any{"waiver": w})
}

// DeleteMigrationWaiver POST /api/v1/migration/waiver/delete
// 撤销指定豁免(写权限 + 审计;不存在时静默成功,由 core 口径决定)。
func DeleteMigrationWaiver(ctx context.Context, c *app.RequestContext) {
	var req struct {
		RepoID   uint   `json:"repo_id"`
		Category string `json:"category"`
		Key      string `json:"key"`
	}
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, "invalid request body: "+err.Error())
		return
	}
	if req.RepoID == 0 || strings.TrimSpace(req.Category) == "" || strings.TrimSpace(req.Key) == "" {
		response.BadRequest(c, "repo_id, category and key are required")
		return
	}
	svc, repo, camp, ok := migrationRepoScope(ctx, c, req.RepoID, authz.ActionWrite)
	if !ok {
		return
	}
	if err := svc.DeleteMigrationWaiver(ctx, repo.ID, req.Category, req.Key); err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "waiver_delete", "migration", camp.Key,
		"撤销搬迁豁免 "+strings.ToLower(strings.TrimSpace(req.Category))+":"+strings.TrimSpace(req.Key),
		fmt.Sprintf("repo_id=%d", repo.ID))
	response.Success(c, map[string]any{"success": true})
}

// migrationRepoScope 解析仓库对及其所属活动,并按活动项目做权限校验。
func migrationRepoScope(ctx context.Context, c *app.RequestContext, repoID uint, action authz.Action) (*corebridge.Service, *corebridge.MigrationRepo, *corebridge.MigrationCampaign, bool) {
	svc, ok := requireSyncService(c)
	if !ok {
		return nil, nil, nil, false
	}
	repo, err := svc.GetMigrationRepo(ctx, repoID)
	if err != nil {
		response.FromError(c, err)
		return nil, nil, nil, false
	}
	camp, err := svc.GetMigrationCampaign(ctx, repo.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return nil, nil, nil, false
	}
	if !RequireProject(ctx, c, action, camp.ProjectID, "migration", camp.Key) {
		return nil, nil, nil, false
	}
	return svc, repo, camp, true
}
