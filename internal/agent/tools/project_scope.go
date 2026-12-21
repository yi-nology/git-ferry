package tools

import (
	"context"
	"fmt"

	oekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// 项目作用域（E2-P2）：MCP/AI 工具层与 HTTP 同一套 Decide。
//
// 工具是进程内直调 core service，不过路由守卫；资源写操作必须先按
// 资源 project_id 判权，否则「全局 readonly + 项目 operator」会被
// 全局角色闸门误拒，而「无项目授权」的用户又可能绕过项目边界。

func normalizeProjectID(id uint) uint {
	if id == 0 {
		return corebridge.DefaultProjectID
	}
	return id
}

// requireProjectWrite 判定当前调用方是否可写指定项目。
//
// 有 Principal（HTTP/MCP/AI 鉴权链注入）时走 Decide；只有 role 的旧链路
// （CLI）退回全局写角色。两者都拒绝时返回错误。
func (r *Registry) requireProjectWrite(ctx context.Context, tool string, projectID uint) error {
	pid := normalizeProjectID(projectID)
	if p, ok := authz.PrincipalFromContext(ctx); ok {
		if !p.Decide(authz.ActionWrite, pid) {
			return oekiterrors.New(fmt.Sprintf("forbidden: 角色 %s 不能写项目 %d（%s）", p.Role, pid, tool))
		}
	} else {
		role := authz.RoleFromContext(ctx)
		if !authz.CanWrite(role) {
			return oekiterrors.New(fmt.Sprintf("forbidden: 角色 %s 不能执行 %s", role, tool))
		}
	}
	// 项目归档后冻结写操作（与 HTTP 的 RequireProject 同一语义）。
	if proj, err := r.svc.GetProject(ctx, pid); err == nil &&
		proj != nil && proj.Status == corebridge.ProjectStatusArchived {
		return oekiterrors.New(fmt.Sprintf("forbidden: 项目 %d 已归档，禁止写操作（%s）", pid, tool))
	}
	return nil
}

// taskProjectID 取任务的项目归属。
//
// 查不到时按默认项目处理：真正的执行路径随后会返回「任务不存在」，
// 这里不因为「资源不存在」拒绝（那会把 not-found 伪装成 forbidden）；
// 也不会因此放宽写权限——不存在的资源没有可变更状态。
func (r *Registry) taskProjectID(ctx context.Context, taskKey string) (uint, error) {
	t, err := r.svc.GetTask(ctx, taskKey)
	if err != nil || t == nil {
		return normalizeProjectID(0), nil
	}
	return normalizeProjectID(t.ProjectID), nil
}

// repoProjectID 取仓库的项目归属（查不到按默认项目，见 taskProjectID）。
func (r *Registry) repoProjectID(ctx context.Context, repoKey string) (uint, error) {
	repo, err := r.svc.GetRepo(ctx, repoKey)
	if err != nil || repo == nil {
		return normalizeProjectID(0), nil
	}
	return normalizeProjectID(repo.ProjectID), nil
}

// historyChannelProjectID 取历史同步通道的项目归属（查不到按默认项目）。
func (r *Registry) historyChannelProjectID(ctx context.Context, channelID uint) (uint, error) {
	ch, err := r.svc.GetHistoryChannel(ctx, channelID)
	if err != nil || ch == nil {
		return normalizeProjectID(0), nil
	}
	return normalizeProjectID(ch.ProjectID), nil
}

// historyTargetProjectID 取推送目标所属通道的项目归属（查不到按默认项目）。
func (r *Registry) historyTargetProjectID(ctx context.Context, targetID uint) (uint, error) {
	t, err := r.svc.GetHistoryTarget(ctx, targetID)
	if err != nil || t == nil {
		return normalizeProjectID(0), nil
	}
	return r.historyChannelProjectID(ctx, t.ChannelID)
}

// migrationCampaignProjectID 取搬迁活动的项目归属（查不到按默认项目）。
func (r *Registry) migrationCampaignProjectID(ctx context.Context, campaignID uint) (uint, error) {
	c, err := r.svc.GetMigrationCampaign(ctx, campaignID)
	if err != nil || c == nil {
		return normalizeProjectID(0), nil
	}
	return normalizeProjectID(c.ProjectID), nil
}

// migrationRepoProjectID 取搬迁仓库对所属活动的项目归属（查不到按默认项目）。
func (r *Registry) migrationRepoProjectID(ctx context.Context, repoID uint) (uint, error) {
	mr, err := r.svc.GetMigrationRepo(ctx, repoID)
	if err != nil || mr == nil {
		return normalizeProjectID(0), nil
	}
	return r.migrationCampaignProjectID(ctx, mr.CampaignID)
}
