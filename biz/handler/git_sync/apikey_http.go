package git_sync

import (
	"context"
	"github.com/oekit/pkg/errors"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/yi-nology/git-ferry-core/service"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

type apiKeyDTO struct {
	ID         uint       `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	UserID     uint       `json:"user_id"`
	Role       string     `json:"role"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func apiKeyDTOFrom(k *corebridge.APIKey) apiKeyDTO {
	return apiKeyDTO{
		ID: k.ID, Name: k.Name, Prefix: k.Prefix, UserID: k.UserID, Role: k.Role,
		ExpiresAt: k.ExpiresAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt, CreatedAt: k.CreatedAt,
	}
}

type createAPIKeyRequest struct {
	UserID    uint   `json:"user_id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	ExpiresAt string `json:"expires_at"` // RFC3339
}

func (r createAPIKeyRequest) expiry() (*time.Time, error) {
	if strings.TrimSpace(r.ExpiresAt) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, r.ExpiresAt)
	if err != nil {
		return nil, errors.New("expires_at must be RFC3339")
	}
	return &t, nil
}

func requireLocalPrincipal(c *app.RequestContext) (uint, bool) {
	p := PrincipalFromRequest(c)
	if p.UserID == 0 {
		response.Biz(c, response.NewBizError(403, "local account required"))
		return 0, false
	}
	return p.UserID, true
}

func createAPIKeyFor(ctx context.Context, c *app.RequestContext, ownerID uint, req createAPIKeyRequest) {
	expiresAt, err := req.expiry()
	if err != nil {
		response.Biz(c, response.NewBizError(400, err.Error()))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	plain, key, err := svc.Auth().CreateAPIKey(ctx, ownerID, req.Name, req.Role, expiresAt, PrincipalFromRequest(c).UserID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrUserNotFound):
			response.NotFound(c, "user not found")
		case errors.Is(err, service.ErrInvalidAPIKey):
			response.Biz(c, response.NewBizError(400, "owner is not active"))
		default:
			response.Biz(c, response.NewBizError(400, err.Error()))
		}
		return
	}
	recordAuditDetail(ctx, c, "api_key.create", "api_key", strconv.FormatUint(uint64(key.ID), 10),
		"创建 API Key "+key.Name, "")
	response.Success(c, map[string]any{"key": apiKeyDTOFrom(key), "plaintext": plain})
}

func listAPIKeys(ctx context.Context, c *app.RequestContext, ownerID uint, all bool) {
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	list, err := svc.Auth().ListAPIKeys(ctx, ownerID, all)
	if err != nil {
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	out := make([]apiKeyDTO, 0, len(list))
	for _, k := range list {
		out = append(out, apiKeyDTOFrom(k))
	}
	response.Success(c, map[string]any{"list": out})
}

func revokeAPIKey(ctx context.Context, c *app.RequestContext, keyID uint, admin bool) {
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	if err := svc.Auth().RevokeAPIKey(ctx, keyID, PrincipalFromRequest(c).UserID, admin); err != nil {
		if errors.Is(err, service.ErrAPIKeyNotFound) || errors.Is(err, service.ErrAPIKeyForbidden) {
			response.NotFound(c, "api key not found")
			return
		}
		response.Biz(c, response.NewBizError(500, err.Error()))
		return
	}
	recordAuditDetail(ctx, c, "api_key.revoke", "api_key", strconv.FormatUint(uint64(keyID), 10),
		"吊销 API Key", "")
	response.Success(c, nil)
}

// ===== 自助 =====

// ListMyAPIKeys GET /api/v1/auth/keys
func ListMyAPIKeys(ctx context.Context, c *app.RequestContext) {
	ownerID, ok := requireLocalPrincipal(c)
	if !ok {
		return
	}
	listAPIKeys(ctx, c, ownerID, false)
}

// CreateMyAPIKey POST /api/v1/auth/keys
func CreateMyAPIKey(ctx context.Context, c *app.RequestContext) {
	ownerID, ok := requireLocalPrincipal(c)
	if !ok {
		return
	}
	var req createAPIKeyRequest
	if err := c.BindJSON(&req); err != nil {
		response.Biz(c, response.NewBizError(400, "invalid request body"))
		return
	}
	createAPIKeyFor(ctx, c, ownerID, req)
}

// RevokeMyAPIKey POST /api/v1/auth/keys/:id/revoke
func RevokeMyAPIKey(ctx context.Context, c *app.RequestContext) {
	if _, ok := requireLocalPrincipal(c); !ok {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid key id"))
		return
	}
	revokeAPIKey(ctx, c, id, false)
}

// ===== 管理员 =====

// AdminListAPIKeys GET /api/v1/api-keys?user_id=
func AdminListAPIKeys(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	userID, _ := strconv.ParseUint(c.Query("user_id"), 10, 64)
	listAPIKeys(ctx, c, uint(userID), true)
}

// AdminCreateAPIKey POST /api/v1/api-keys
func AdminCreateAPIKey(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	var req createAPIKeyRequest
	if err := c.BindJSON(&req); err != nil || req.UserID == 0 {
		response.Biz(c, response.NewBizError(400, "user_id is required"))
		return
	}
	createAPIKeyFor(ctx, c, req.UserID, req)
}

// AdminRevokeAPIKey POST /api/v1/api-keys/:id/revoke
func AdminRevokeAPIKey(ctx context.Context, c *app.RequestContext) {
	if !requireAdminRole(c) {
		return
	}
	id, ok := paramUint(c, "id")
	if !ok {
		response.Biz(c, response.NewBizError(400, "invalid key id"))
		return
	}
	revokeAPIKey(ctx, c, id, true)
}
