package git_sync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	hertzserver "github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

func accessReviewEngine(role authz.Role) *hertzserver.Hertz {
	h := hertzserver.Default()
	inject := func(ctx context.Context, c *app.RequestContext) {
		SetPrincipal(c, authz.Principal{UserID: 1, Username: "reviewer", Role: role, Source: "test"})
		c.Next(ctx)
	}
	h.GET("/api/v1/ops/access-review", inject, AccessReview)
	return h
}

// TestAccessReview_AdminOnly 访问复核只对全局 admin 开放，报告覆盖用户/项目/授权。
func TestAccessReview_AdminOnly(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	_, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: fmt.Sprintf("access-review-%d", time.Now().UnixNano()),
		Password: "access-review-pass-1", Role: model.RoleReadonly,
	})
	require.NoError(t, err)

	w := ut.PerformRequest(accessReviewEngine(authz.RoleOperator).Engine,
		http.MethodGet, "/api/v1/ops/access-review", nil)
	assert.Equal(t, http.StatusForbidden, w.Code, "operator 不应看到全量访问面")

	w = ut.PerformRequest(accessReviewEngine(authz.RoleAdmin).Engine,
		http.MethodGet, "/api/v1/ops/access-review", nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())

	var env struct {
		Code int `json:"code"`
		Data struct {
			TotalUsers int `json:"total_users"`
			Summary    struct {
				Users        int `json:"users"`
				Projects     int `json:"projects"`
				GlobalAdmins int `json:"global_admins"`
			} `json:"summary"`
			Users    []map[string]any `json:"users"`
			Projects []map[string]any `json:"projects"`
			Grants   []map[string]any `json:"grants"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), "body=%s", w.Body.String())
	assert.Equal(t, 200, env.Code)
	assert.GreaterOrEqual(t, env.Data.TotalUsers, 1)
	assert.NotEmpty(t, env.Data.Users)
	assert.NotEmpty(t, env.Data.Projects, "至少应有 default 项目")
	assert.Equal(t, env.Data.TotalUsers, env.Data.Summary.Users)
}
