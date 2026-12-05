package git_sync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	hertzserver "github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

func auditStatsEngine(role authz.Role) *hertzserver.Hertz {
	h := hertzserver.Default()
	inject := func(ctx context.Context, c *app.RequestContext) {
		SetPrincipal(c, authz.Principal{UserID: 1, Username: "auditor", Role: role, Source: "test"})
		c.Next(ctx)
	}
	h.GET("/api/v1/ops/audit-stats", inject, AuditStats)
	return h
}

// TestAuditStats_AdminOnlyAndAggregation 只有全局 admin 可读；统计按 actor 收窄，
// 拒绝事件按 action/resource/project/日期聚合。
func TestAuditStats_AdminOnlyAndAggregation(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	actor := fmt.Sprintf("audit-stats-%d", time.Now().UnixNano())
	entries := []*corebridge.OperationLog{
		{Action: "authz.deny", ResourceType: "task", ResourceKey: "t1", Actor: actor, Status: "failed", Detail: "action=write project_id=7 role=readonly"},
		{Action: "authz.deny", ResourceType: "history_channel", ResourceKey: "9", Actor: actor, Status: "failed", Detail: "action=manage project_id=7 role=operator"},
		{Action: "update", ResourceType: "repo", ResourceKey: "r1", Actor: actor, Status: "success"},
		{Action: "auth.login", ResourceType: "user", ResourceKey: actor, Actor: actor, Status: "failed"},
	}
	for _, e := range entries {
		require.NoError(t, svc.RecordOperation(context.Background(), e))
	}

	w := ut.PerformRequest(auditStatsEngine(authz.RoleOperator).Engine,
		http.MethodGet, "/api/v1/ops/audit-stats?actor="+url.QueryEscape(actor), nil)
	assert.Equal(t, http.StatusForbidden, w.Code, "operator 不应看到全量审计统计")

	w = ut.PerformRequest(auditStatsEngine(authz.RoleAdmin).Engine,
		http.MethodGet, "/api/v1/ops/audit-stats?days=1&limit=1000&actor="+url.QueryEscape(actor), nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())

	var env struct {
		Code int `json:"code"`
		Data struct {
			Scanned int `json:"scanned"`
			Total   int `json:"total"`
			Summary struct {
				Total          int `json:"total"`
				Denied         int `json:"denied"`
				Failed         int `json:"failed"`
				LoginFailures  int `json:"login_failures"`
				SecurityEvents int `json:"security_events"`
			} `json:"summary"`
			ByAction []struct {
				Key   string `json:"key"`
				Count int    `json:"count"`
			} `json:"by_action"`
			DeniedByProject []struct {
				Key   string `json:"key"`
				Count int    `json:"count"`
			} `json:"denied_by_project"`
			DailyDenials []struct {
				Date  string `json:"date"`
				Count int    `json:"count"`
			} `json:"daily_denials"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), "body=%s", w.Body.String())
	assert.Equal(t, 200, env.Code)
	assert.Equal(t, 4, env.Data.Total)
	assert.Equal(t, 4, env.Data.Scanned)
	assert.Equal(t, 4, env.Data.Summary.Total)
	assert.Equal(t, 2, env.Data.Summary.Denied)
	assert.Equal(t, 3, env.Data.Summary.Failed)
	assert.Equal(t, 1, env.Data.Summary.LoginFailures)
	assert.Equal(t, 2, env.Data.Summary.SecurityEvents)
	require.Len(t, env.Data.DeniedByProject, 1)
	assert.Equal(t, "7", env.Data.DeniedByProject[0].Key)
	assert.Equal(t, 2, env.Data.DeniedByProject[0].Count)
	require.Len(t, env.Data.DailyDenials, 1)
	assert.Equal(t, 2, env.Data.DailyDenials[0].Count)
	foundDeny := false
	for _, it := range env.Data.ByAction {
		if it.Key == "authz.deny" {
			foundDeny = true
			assert.Equal(t, 2, it.Count)
		}
	}
	assert.True(t, foundDeny, "by_action 应包含 authz.deny")
}
