package git_sync

import (
	"context"
	"github.com/oekit/pkg/errors"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/yi-nology/git-ferry-core/service"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

type userDTO struct {
	ID                 uint   `json:"id"`
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	Email              string `json:"email"`
	Source             string `json:"source"`
	Role               string `json:"role"`
	Status             string `json:"status"`
	MustChangePassword bool   `json:"must_change_password"`
	LastLoginAt        string `json:"last_login_at,omitempty"`
	CreatedAt          string `json:"created_at"`
}

func userDTOFrom(u *corebridge.User, role string) userDTO {
	dto := userDTO{
		ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email,
		Source: u.Source, Role: role, Status: u.Status,
		MustChangePassword: u.MustChangePassword,
		CreatedAt:          u.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if u.LastLoginAt != nil {
		dto.LastLoginAt = u.LastLoginAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return dto
}

func paramUint(c *app.RequestContext, name string) (uint, bool) {
	v, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || v == 0 {
		return 0, false
	}
	return uint(v), true
}

func mapIdentityError(c *app.RequestContext, err error) {
	switch {
	case errors.Is(err, service.ErrUserNotFound):
		response.NotFound(c, "user not found")
	case errors.Is(err, service.ErrUserExists):
		response.Biz(c, response.NewBizError(409, "user already exists"))
	case errors.Is(err, service.ErrLastAdmin):
		response.Biz(c, response.NewBizError(409, "cannot remove the last active admin"))
	case errors.Is(err, service.ErrInvalidUsername),
		errors.Is(err, service.ErrPasswordPolicy):
		response.Biz(c, response.NewBizError(400, err.Error()))
	default:
		response.Biz(c, response.NewBizError(400, err.Error()))
	}
}

// ListUsers GET /api/v1/users
func ListUsers(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, total, err := svc.Auth().ListUsers(ctx, corebridge.UserFilter{
		Search: strings.TrimSpace(c.Query("search")),
		Status: strings.TrimSpace(c.Query("status")),
		Offset: offset, Limit: limit,
	})
	if err != nil {
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	// 批量取角色(一条 IN 查询):逐人 EffectiveRole 是 N+1(上限 200 行 ×
	// 每行 1-2 条查询)。单个查询失败时回退逐人(保持可用,只慢)。
	ids := make([]uint, 0, len(list))
	for _, u := range list {
		ids = append(ids, u.ID)
	}
	roles, err := svc.Auth().EffectiveRoles(ctx, ids)
	if err != nil {
		roles = nil
	}
	out := make([]userDTO, 0, len(list))
	for _, u := range list {
		role, ok := roles[u.ID]
		if !ok {
			role, _ = svc.Auth().EffectiveRole(ctx, u.ID)
		}
		out = append(out, userDTOFrom(u, role))
	}
	response.Success(c, map[string]any{"list": out, "total": total})
}

type createUserRequest struct {
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	Email              string `json:"email"`
	Password           string `json:"password"`
	Role               string `json:"role"`
	MustChangePassword bool   `json:"must_change_password"`
}

// CreateUser POST /api/v1/users
func CreateUser(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	var req createUserRequest
	if err := c.BindJSON(&req); err != nil {
		response.Biz(c, response.NewBizError(400, "invalid request body"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	u, err := svc.Auth().CreateUser(ctx, corebridge.CreateUserInput{
		Username: req.Username, DisplayName: req.DisplayName, Email: req.Email,
		Password: req.Password, Role: req.Role, MustChangePassword: req.MustChangePassword,
	})
	if err != nil {
		mapIdentityError(c, err)
		return
	}
	role, _ := svc.Auth().EffectiveRole(ctx, u.ID)
	recordAuditDetail(ctx, c, "user.create", "user", u.Username, "创建用户 "+u.Username, "")
	response.Created(c, userDTOFrom(u, role))
}

type updateUserRequest struct {
	DisplayName *string `json:"display_name"`
	Email       *string `json:"email"`
}

// UpdateUser PATCH /api/v1/users/:id
func UpdateUser(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	var req updateUserRequest
	if err := c.BindJSON(&req); err != nil {
		response.Biz(c, response.NewBizError(400, "invalid request body"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	u, err := svc.Auth().UpdateUser(ctx, id, corebridge.UpdateUserInput{DisplayName: req.DisplayName, Email: req.Email})
	if err != nil {
		mapIdentityError(c, err)
		return
	}
	role, _ := svc.Auth().EffectiveRole(ctx, u.ID)
	recordAuditDetail(ctx, c, "user.update", "user", u.Username, "更新用户 "+u.Username, "")
	response.Success(c, userDTOFrom(u, role))
}

type setRoleRequest struct {
	Role string `json:"role"`
}

// SetUserRole POST /api/v1/users/:id/role
func SetUserRole(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	var req setRoleRequest
	if err := c.BindJSON(&req); err != nil || req.Role == "" {
		response.Biz(c, response.NewBizError(400, "role is required"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	oldRole, _ := svc.Auth().EffectiveRole(ctx, id)
	if err := svc.Auth().SetUserRole(ctx, id, req.Role, PrincipalFromRequest(c).UserID); err != nil {
		mapIdentityError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "user.role", "user", strconv.FormatUint(uint64(id), 10),
		"修改角色 "+oldRole+" → "+req.Role, "")
	response.Success(c, map[string]any{"id": id, "role": req.Role})
}

type setStatusRequest struct {
	Status string `json:"status"`
}

// SetUserStatus POST /api/v1/users/:id/status
func SetUserStatus(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	var req setStatusRequest
	if err := c.BindJSON(&req); err != nil || req.Status == "" {
		response.Biz(c, response.NewBizError(400, "status is required"))
		return
	}
	actor := PrincipalFromRequest(c)
	if id == actor.UserID && req.Status == "disabled" {
		response.Biz(c, response.NewBizError(400, "cannot disable your own account"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	if err := svc.Auth().SetUserStatus(ctx, id, req.Status, actor.UserID); err != nil {
		mapIdentityError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "user.status", "user", strconv.FormatUint(uint64(id), 10),
		"设置状态 "+req.Status, "")
	response.Success(c, map[string]any{"id": id, "status": req.Status})
}

type resetPasswordRequest struct {
	Password string `json:"password"`
}

// ResetUserPassword POST /api/v1/users/:id/password/reset
func ResetUserPassword(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	var req resetPasswordRequest
	_ = c.BindJSON(&req)
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	plain, err := svc.Auth().ResetPassword(ctx, id, req.Password, true)
	if err != nil {
		mapIdentityError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "auth.password.reset", "user", strconv.FormatUint(uint64(id), 10),
		"重置密码", "")
	response.Success(c, map[string]any{"password": plain})
}

// ListUserSessions GET /api/v1/users/:id/sessions
func ListUserSessions(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	list, err := svc.Auth().ListSessions(ctx, id)
	if err != nil {
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	out := make([]sessionDTO, 0, len(list))
	for _, s := range list {
		out = append(out, sessionDTOFrom(s, 0))
	}
	response.Success(c, map[string]any{"list": out})
}

// RevokeUserSessions POST /api/v1/users/:id/sessions/revoke-all
func RevokeUserSessions(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid user id"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	n, err := svc.Auth().RevokeUserSessions(ctx, id, 0)
	if err != nil {
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	recordAuditDetail(ctx, c, "auth.session.revoke", "user", strconv.FormatUint(uint64(id), 10),
		"全量吊销会话", "")
	response.Success(c, map[string]any{"revoked": n})
}
