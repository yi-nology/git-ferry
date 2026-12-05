package git_sync

import (
	"context"
	"strconv"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ===== E3 访问复核（季度 access review） =====

type accessReviewUser struct {
	ID            uint              `json:"id"`
	Username      string            `json:"username"`
	DisplayName   string            `json:"display_name"`
	Status        string            `json:"status"`
	Source        string            `json:"source"`
	GlobalRole    string            `json:"global_role"`
	Projects      map[string]string `json:"projects,omitempty"`
	ActiveAPIKeys int               `json:"active_api_keys"`
	LastLoginAt   *time.Time        `json:"last_login_at,omitempty"`
}

type accessReviewProject struct {
	ID     uint   `json:"id"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type accessReviewGrant struct {
	ID          uint   `json:"id"`
	ProjectID   uint   `json:"project_id"`
	SubjectType string `json:"subject_type"`
	SubjectID   uint   `json:"subject_id"`
	Role        string `json:"role"`
}

type accessReviewSummary struct {
	Users            int `json:"users"`
	ActiveUsers      int `json:"active_users"`
	GlobalAdmins     int `json:"global_admins"`
	ProjectGrants    int `json:"project_grants"`
	Projects         int `json:"projects"`
	ActiveAPIKeys    int `json:"active_api_keys"`
	UsersWithoutRole int `json:"users_without_explicit_role"`
}

// AccessReview GET /api/v1/ops/access-review
//
// 输出「用户 × 全局角色 × 项目角色 × 活跃 Key × 最后登录」的复核视图，
// 以及项目与授权清单。只读；仅全局 admin。
//
// limit 限制参与复核的用户数（默认 500，最大 2000），避免超大目录下
// 每个用户一次 EffectiveAccess 聚合把请求拖垮；total 仍返回真实总数，
// 被截断时调用方应分页/缩小范围。
func AccessReview(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.InternalError(c, "service unavailable")
		return
	}
	limit := convert.Str2Int(c.Query("limit"), 500)
	if limit <= 0 {
		limit = 500
	}
	if limit > 2000 {
		limit = 2000
	}
	users, totalUsers, err := svc.Auth().ListUsers(ctx, corebridge.UserFilter{Limit: limit})
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}

	keys, err := svc.Auth().ListAPIKeys(ctx, 0, true)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	now := time.Now()
	activeKeysByUser := make(map[uint]int, len(users))
	activeKeys := 0
	for _, k := range keys {
		if k.RevokedAt != nil {
			continue
		}
		if k.ExpiresAt != nil && k.ExpiresAt.Before(now) {
			continue
		}
		activeKeysByUser[k.UserID]++
		activeKeys++
	}

	projects, err := svc.ProjectAdmin().ListProjects(ctx)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	projectList := make([]accessReviewProject, 0, len(projects))
	grantList := make([]accessReviewGrant, 0)
	for _, p := range projects {
		projectList = append(projectList, accessReviewProject{
			ID: p.ID, Key: p.Key, Name: p.Name, Status: p.Status,
		})
		grants, gerr := svc.ProjectAdmin().ListGrants(ctx, p.ID)
		if gerr != nil {
			response.InternalError(c, gerr.Error())
			return
		}
		for _, g := range grants {
			grantList = append(grantList, accessReviewGrant{
				ID: g.ID, ProjectID: g.ProjectID, SubjectType: g.SubjectType,
				SubjectID: g.SubjectID, Role: g.Role,
			})
		}
	}

	out := make([]accessReviewUser, 0, len(users))
	summary := accessReviewSummary{
		Users: int(totalUsers), Projects: len(projectList),
		ProjectGrants: len(grantList), ActiveAPIKeys: activeKeys,
	}
	for _, u := range users {
		global, projectRoles, aerr := svc.Auth().EffectiveAccess(ctx, u.ID)
		if aerr != nil {
			response.InternalError(c, aerr.Error())
			return
		}
		row := accessReviewUser{
			ID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
			Status: u.Status, Source: u.Source, GlobalRole: global,
			ActiveAPIKeys: activeKeysByUser[u.ID], LastLoginAt: u.LastLoginAt,
		}
		if len(projectRoles) > 0 {
			row.Projects = make(map[string]string, len(projectRoles))
			for id, role := range projectRoles {
				row.Projects[strconv.FormatUint(uint64(id), 10)] = role
			}
		}
		if u.Status == "active" {
			summary.ActiveUsers++
		}
		if global == "admin" {
			summary.GlobalAdmins++
		}
		if len(projectRoles) == 0 && global == "readonly" {
			summary.UsersWithoutRole++
		}
		out = append(out, row)
	}

	response.Success(c, map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"total_users":  totalUsers,
		"truncated":    int64(len(users)) < totalUsers,
		"summary":      summary,
		"users":        out,
		"projects":     projectList,
		"grants":       grantList,
	})
}
