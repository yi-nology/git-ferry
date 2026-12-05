package git_sync

import (
	"context"
	"fmt"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ===== E2 项目作用域：HTTP 侧决策与项目/组/授权管理 =====

// RequireProject 对指定项目做单点决策；拒绝时写 403 与审计 authz.deny。
//
// 项目归档（archived）后冻结一切写/治理动作 —— 归档语义是只读留档；
// 连全局 admin 也不能继续改归档项目里的资源（要改先恢复项目）。
func RequireProject(ctx context.Context, c *app.RequestContext, action authz.Action, projectID uint, resourceType, resourceKey string) bool {
	p := PrincipalFromRequest(c)
	if !p.Decide(action, projectID) {
		RecordSecurityEvent(c, "authz.deny", resourceType, resourceKey,
			fmt.Sprintf("action=%s project_id=%d role=%s", action, projectID, p.Role))
		response.Biz(c, response.NewBizError(403,
			fmt.Sprintf("forbidden: %s requires project %d role", action, projectID)))
		c.Abort()
		return false
	}
	if action != authz.ActionRead {
		if proj, err := GetSyncService().GetProject(ctx, projectID); err == nil &&
			proj != nil && proj.Status == corebridge.ProjectStatusArchived {
			RecordSecurityEvent(c, "authz.deny", resourceType, resourceKey,
				fmt.Sprintf("action=%s project_id=%d archived=true", action, projectID))
			response.Biz(c, response.NewBizError(403,
				fmt.Sprintf("forbidden: project %d is archived", projectID)))
			c.Abort()
			return false
		}
	}
	return true
}

// RequireGlobalAdmin 仅全局管理员可管理项目/用户组。
func RequireGlobalAdmin(c *app.RequestContext) bool {
	if PrincipalFromRequest(c).IsAdmin() {
		return true
	}
	response.Biz(c, response.NewBizError(403, "forbidden: admin role required"))
	c.Abort()
	return false
}

// ensureProject 校验项目存在且未归档；projectID=0 归一化为默认项目。
func ensureProject(ctx context.Context, c *app.RequestContext, projectID uint) (uint, bool) {
	if projectID == 0 {
		return corebridge.DefaultProjectID, true
	}
	svc := GetSyncService()
	if svc == nil {
		response.InternalError(c, "service unavailable")
		return 0, false
	}
	p, err := svc.ProjectAdmin().GetProject(ctx, projectID)
	if err != nil {
		response.BadRequest(c, fmt.Sprintf("project %d not found", projectID))
		return 0, false
	}
	if p.Status == corebridge.ProjectStatusArchived {
		response.Biz(c, response.NewBizError(403,
			fmt.Sprintf("forbidden: project %d is archived", projectID)))
		c.Abort()
		return 0, false
	}
	return projectID, true
}

// normalizeProjectID 把 0 归一化为默认项目（迁移前的存量资源）。
func normalizeProjectID(id uint) uint {
	if id == 0 {
		return corebridge.DefaultProjectID
	}
	return id
}

func lookupFailed(c *app.RequestContext, what string, err error) {
	if err == nil {
		response.NotFound(c, what+" not found")
		return
	}
	response.NotFound(c, fmt.Sprintf("%s not found: %v", what, err))
}

// projectIDForRepo 按仓库 key 取项目归属。
func projectIDForRepo(ctx context.Context, c *app.RequestContext, key string) (uint, bool) {
	r, err := GetSyncService().GetRepo(ctx, key)
	if err != nil || r == nil {
		lookupFailed(c, "repo "+key, err)
		return 0, false
	}
	return normalizeProjectID(r.ProjectID), true
}

// projectIDForMirrorChannel 按通道 ID 取项目归属。
func projectIDForMirrorChannel(c *app.RequestContext, channelID uint) (uint, bool) {
	ch, err := GetSyncService().Mirror().GetMirrorChannel(channelID)
	if err != nil || ch == nil {
		lookupFailed(c, "mirror channel", err)
		return 0, false
	}
	return normalizeProjectID(ch.ProjectID), true
}

// projectIDForMirrorTarget 按目标 ID 取所属通道的项目归属。
func projectIDForMirrorTarget(c *app.RequestContext, targetID uint) (uint, bool) {
	t, err := GetSyncService().Mirror().GetMirrorTarget(targetID)
	if err != nil || t == nil {
		lookupFailed(c, "mirror target", err)
		return 0, false
	}
	return projectIDForMirrorChannel(c, t.ChannelID)
}

// projectIDForHistoryChannel 按通道 ID 取项目归属。
func projectIDForHistoryChannel(ctx context.Context, c *app.RequestContext, channelID uint) (uint, bool) {
	ch, err := GetSyncService().GetHistoryChannel(ctx, channelID)
	if err != nil || ch == nil {
		lookupFailed(c, "history channel", err)
		return 0, false
	}
	return normalizeProjectID(ch.ProjectID), true
}

// projectIDForHistoryTarget 按推送目标 ID 取所属通道的项目归属。
func projectIDForHistoryTarget(ctx context.Context, c *app.RequestContext, targetID uint) (uint, bool) {
	t, err := GetSyncService().History().GetHistoryTarget(targetID)
	if err != nil || t == nil {
		lookupFailed(c, "history target", err)
		return 0, false
	}
	return projectIDForHistoryChannel(ctx, c, t.ChannelID)
}

// projectIDForRule 按规则 ID 取项目归属（规则跟随仓库）。
func projectIDForRule(ctx context.Context, c *app.RequestContext, ruleID uint) (uint, bool) {
	r, err := GetSyncService().GetRule(ctx, ruleID)
	if err != nil || r == nil {
		lookupFailed(c, "webhook rule", err)
		return 0, false
	}
	return projectIDForRepo(ctx, c, r.RepoKey)
}

// projectIDForEvent 按事件 ID 取项目归属（事件跟随仓库）。
func projectIDForEvent(ctx context.Context, c *app.RequestContext, eventID uint) (uint, bool) {
	e, err := GetSyncService().FindEventByID(eventID)
	if err != nil || e == nil {
		lookupFailed(c, "webhook event", err)
		return 0, false
	}
	return projectIDForRepo(ctx, c, e.RepoKey)
}

// requireRepoWrite 若给了仓库 key，则要求调用方对仓库所属项目有写权限。
//
// 用于「跨项目引用」校验：项目 A 的任务可以把内容推到项目 B 的仓库，
// 只持有 A 的 operator 不能借任务拿到 B 的写权限。
func requireRepoWrite(ctx context.Context, c *app.RequestContext, repoKey, resourceType, resourceKey string) bool {
	if repoKey == "" {
		return true
	}
	projectID, ok := projectIDForRepo(ctx, c, repoKey)
	if !ok {
		return false
	}
	return RequireProject(ctx, c, authz.ActionWrite, projectID, resourceType, resourceKey)
}

// requireHistoryChannelWrite 历史通道写判定：通道项目 + 目标仓库所属项目。
func requireHistoryChannelWrite(ctx context.Context, c *app.RequestContext, channelID uint) bool {
	ch, err := GetSyncService().GetHistoryChannel(ctx, channelID)
	if err != nil || ch == nil {
		lookupFailed(c, "history channel", err)
		return false
	}
	key := strconv.FormatUint(uint64(channelID), 10)
	if !RequireProject(ctx, c, authz.ActionWrite, normalizeProjectID(ch.ProjectID), "history-channel", key) {
		return false
	}
	return requireRepoWrite(ctx, c, ch.TargetRepoKey, "history-target-repo", key)
}

// requireTaskKeysWrite webhook 规则关联任务的项目写判定。
func requireTaskKeysWrite(ctx context.Context, c *app.RequestContext, taskKeys []string) bool {
	p := PrincipalFromRequest(c)
	for _, key := range taskKeys {
		t, err := GetSyncService().GetTask(ctx, key)
		if err != nil || t == nil {
			response.BadRequest(c, fmt.Sprintf("task %s not found", key))
			return false
		}
		pid := normalizeProjectID(t.ProjectID)
		if !p.Decide(authz.ActionWrite, pid) {
			RecordSecurityEvent(c, "authz.deny", "task", key,
				fmt.Sprintf("action=write project_id=%d role=%s (webhook rule task key)", pid, p.Role))
			response.Biz(c, response.NewBizError(403,
				fmt.Sprintf("forbidden: task %s belongs to project %d", key, pid)))
			c.Abort()
			return false
		}
	}
	return true
}

func pathID(c *app.RequestContext) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid id")
		return 0, false
	}
	return uint(id), true
}

// ===== 用户目录（项目授权选择主体用） =====

type directoryUser struct {
	ID          uint   `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

// UserDirectory 供任意已认证用户按关键字查找可授权用户（仅 id/用户名/显示名）。
// 项目 admin 未必是全局 admin，不能走 /users 管理端点。
func UserDirectory(ctx context.Context, c *app.RequestContext) {
	svc := GetSyncService()
	if svc == nil {
		response.InternalError(c, "service unavailable")
		return
	}
	search := c.Query("search")
	if len(search) > 64 {
		search = search[:64]
	}
	users, total, err := svc.Auth().ListUsers(ctx, corebridge.UserFilter{
		Search: search, Status: model.UserStatusActive, Offset: 0, Limit: 200,
	})
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	out := make([]directoryUser, 0, len(users))
	for _, u := range users {
		out = append(out, directoryUser{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName})
	}
	response.Success(c, map[string]any{"list": out, "total": total})
}

// ===== 项目 =====

func ListProjects(ctx context.Context, c *app.RequestContext) {
	svc := GetSyncService()
	if svc == nil {
		response.InternalError(c, "service unavailable")
		return
	}
	list, err := svc.ProjectAdmin().ListProjects(ctx)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, map[string]any{"list": list})
}

type createProjectRequest struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func CreateProject(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	var req createProjectRequest
	if err := c.BindJSON(&req); err != nil || req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}
	p, err := GetSyncService().ProjectAdmin().CreateProject(ctx, corebridge.CreateProjectInput{
		Key: req.Key, Name: req.Name, Description: req.Description,
	}, PrincipalFromRequest(c).UserID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "create", "project", p.Key, "创建项目 "+p.Name, "")
	response.Created(c, p)
}

type updateProjectRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
}

func UpdateProject(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req updateProjectRequest
	if err := c.BindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	p, err := GetSyncService().ProjectAdmin().UpdateProject(ctx, id, corebridge.UpdateProjectInput{
		Name: req.Name, Description: req.Description, Status: req.Status,
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "update", "project", p.Key, "更新项目 "+p.Key, "")
	response.Success(c, p)
}

// ===== 用户组 =====

func ListGroups(ctx context.Context, c *app.RequestContext) {
	list, err := GetSyncService().ProjectAdmin().ListGroups(ctx)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, map[string]any{"list": list})
}

type groupRequest struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func CreateGroup(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	var req groupRequest
	if err := c.BindJSON(&req); err != nil || req.Key == "" {
		response.BadRequest(c, "key is required")
		return
	}
	g, err := GetSyncService().ProjectAdmin().CreateGroup(ctx, corebridge.GroupInput{
		Key: req.Key, Name: req.Name, Description: req.Description,
	}, PrincipalFromRequest(c).UserID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "create", "group", g.Key, "创建用户组 "+g.Name, "")
	response.Created(c, g)
}

func UpdateGroup(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req groupRequest
	if err := c.BindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	g, err := GetSyncService().ProjectAdmin().UpdateGroup(ctx, id, corebridge.GroupInput{
		Key: req.Key, Name: req.Name, Description: req.Description,
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "update", "group", g.Key, "更新用户组 "+g.Key, "")
	response.Success(c, g)
}

func DeleteGroup(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := GetSyncService().ProjectAdmin().DeleteGroup(ctx, id); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "delete", "group", strconv.FormatUint(uint64(id), 10), "删除用户组", "")
	response.NoContent(c)
}

func ListGroupMembers(ctx context.Context, c *app.RequestContext) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	list, err := GetSyncService().ProjectAdmin().ListGroupMembers(ctx, id)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, map[string]any{"list": list})
}

type groupMemberRequest struct {
	UserID uint `json:"user_id"`
}

func AddGroupMember(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req groupMemberRequest
	if err := c.BindJSON(&req); err != nil || req.UserID == 0 {
		response.BadRequest(c, "user_id is required")
		return
	}
	if err := GetSyncService().ProjectAdmin().AddGroupMember(ctx, id, req.UserID); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "add_member", "group", strconv.FormatUint(uint64(id), 10),
		fmt.Sprintf("用户组添加成员 user_id=%d", req.UserID), "")
	response.Success(c, nil)
}

func RemoveGroupMember(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req groupMemberRequest
	if err := c.BindJSON(&req); err != nil || req.UserID == 0 {
		response.BadRequest(c, "user_id is required")
		return
	}
	if err := GetSyncService().ProjectAdmin().RemoveGroupMember(ctx, id, req.UserID); err != nil {
		response.InternalError(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "remove_member", "group", strconv.FormatUint(uint64(id), 10),
		fmt.Sprintf("用户组移除成员 user_id=%d", req.UserID), "")
	response.Success(c, nil)
}

// ===== 项目授权 =====

func ListProjectGrants(ctx context.Context, c *app.RequestContext) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionManage, id, "project", strconv.FormatUint(uint64(id), 10)) {
		return
	}
	list, err := GetSyncService().ProjectAdmin().ListGrants(ctx, id)
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	response.Success(c, map[string]any{"list": list})
}

type grantRequest struct {
	SubjectType string `json:"subject_type"`
	SubjectID   uint   `json:"subject_id"`
	Role        string `json:"role"`
}

func SetProjectGrant(ctx context.Context, c *app.RequestContext) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionManage, id, "project", strconv.FormatUint(uint64(id), 10)) {
		return
	}
	var req grantRequest
	if err := c.BindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	b, err := GetSyncService().ProjectAdmin().SetGrant(ctx,
		req.SubjectType, req.SubjectID, id, req.Role, PrincipalFromRequest(c).UserID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "grant", "project", strconv.FormatUint(uint64(id), 10),
		fmt.Sprintf("授权 %s#%d role=%s", req.SubjectType, req.SubjectID, req.Role), "")
	response.Created(c, b)
}

func DeleteProjectGrant(ctx context.Context, c *app.RequestContext) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionManage, id, "project", strconv.FormatUint(uint64(id), 10)) {
		return
	}
	gid, err := strconv.ParseUint(c.Param("grantId"), 10, 64)
	if err != nil || gid == 0 {
		response.BadRequest(c, "invalid grant id")
		return
	}
	if err := GetSyncService().ProjectAdmin().DeleteGrant(ctx, uint(gid)); err != nil {
		response.NotFound(c, "grant not found")
		return
	}
	recordAuditDetail(ctx, c, "revoke", "project", strconv.FormatUint(uint64(id), 10),
		fmt.Sprintf("撤销授权 grant_id=%d", gid), "")
	response.NoContent(c)
}

// ===== 资源搬迁 =====

type moveResourceRequest struct {
	ResourceType    string `json:"resource_type"`
	Identifier      string `json:"identifier"`
	TargetProjectID uint   `json:"target_project_id"`
}

// MoveProjectResource 把 source 项目内资源搬到 target 项目。
//
// 要求对**源与目标**都有 manage（全局 admin 天然满足）：搬迁会同时改变
// 两侧的访问面，只有一侧权限不足以决定。
func MoveProjectResource(ctx context.Context, c *app.RequestContext) {
	sourceID, ok := pathID(c)
	if !ok {
		return
	}
	var req moveResourceRequest
	if err := c.BindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.ResourceType == "" || req.Identifier == "" || req.TargetProjectID == 0 {
		response.BadRequest(c, "resource_type, identifier and target_project_id are required")
		return
	}
	targetID, ok := ensureProject(ctx, c, req.TargetProjectID)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionManage, sourceID, "project",
		strconv.FormatUint(uint64(sourceID), 10)) {
		return
	}
	if !RequireProject(ctx, c, authz.ActionManage, targetID, "project",
		strconv.FormatUint(uint64(targetID), 10)) {
		return
	}
	if err := GetSyncService().ProjectAdmin().MoveResource(ctx,
		req.ResourceType, req.Identifier, sourceID, targetID); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	recordAuditDetail(ctx, c, "project.resource.move", "project",
		strconv.FormatUint(uint64(sourceID), 10),
		fmt.Sprintf("%s %s 搬迁到项目 %d", req.ResourceType, req.Identifier, targetID), "")
	response.Success(c, map[string]any{
		"resource_type": req.ResourceType, "identifier": req.Identifier,
		"source_project_id": sourceID, "target_project_id": targetID,
	})
}
