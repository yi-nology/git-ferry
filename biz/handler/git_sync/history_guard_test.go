package git_sync

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	hertzserver "github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// ===== P2a 回归(2026-12-20 安全深扫):history/delete 无写守卫 =====
//
// POST /api/v1/sync/history/delete 此前只校验 id>0 即删——readonly(含
// OIDC 默认角色)可批量删除任意执行历史;同族 TaskDelete/TaskUpdate/
// TaskRun 都是 GetTask → RequireProject(ActionWrite) 矩阵,唯独这条漏了。
// 修复:run → task → project 归属链 + 写权限校验,与同族对齐。

func histGuardEngine(role authz.Role) *hertzserver.Hertz {
	h := hertzserver.Default()
	inject := func(ctx context.Context, c *app.RequestContext) {
		SetPrincipal(c, authz.Principal{UserID: 1, Username: "hist", Role: role, Source: "test"})
		c.Next(ctx)
	}
	h.POST("/api/v1/sync/history/delete", inject, DeleteHistory)
	return h
}

func TestDeleteHistory_RequiresWriteOnTaskProject(t *testing.T) {
	setupOpsHTTP(t)
	svc := GetSyncService()
	ctx := context.Background()

	// 种任务(project 7)+ 直跑落一条 run(repo 不存在会在执行期失败,
	// run 行已落库——正是「失败记录清理」的真实形态)。
	_, err := svc.CreateTask(ctx, &model.CreateTaskRequest{
		ProjectID: 7, Key: "hist-guard-1", Name: "守卫演练",
		SourceRepoKey: "a/b", SourceBranch: "main",
		TargetRepoKey: "c/d", TargetBranch: "main", SyncMode: "single",
	})
	require.NoError(t, err)
	_ = svc.RunTaskWithTrigger(ctx, "hist-guard-1", model.TriggerManual, nil)
	runs, _, err := svc.ListHistory(ctx, "hist-guard-1", 0, 10)
	require.NoError(t, err)
	require.NotEmpty(t, runs, "直跑必须落一条 run 行")
	runID := runs[0].ID

	delBody := func() *ut.Body {
		b := `{"id":` + strconv.FormatUint(uint64(runID), 10) + `}`
		return &ut.Body{Body: strings.NewReader(b), Len: len(b)}
	}
	runExists := func() bool {
		rs, _, err := svc.ListHistory(ctx, "hist-guard-1", 0, 10)
		require.NoError(t, err)
		for _, r := range rs {
			if r.ID == runID {
				return true
			}
		}
		return false
	}

	// readonly:必须 403(authz.deny),记录保持存在。
	w := ut.PerformRequest(histGuardEngine(authz.RoleReadonly).Engine,
		http.MethodPost, "/api/v1/sync/history/delete", delBody(),
		ut.Header{Key: "Content-Type", Value: "application/json"})
	assert.Equal(t, http.StatusForbidden, w.Code, "readonly 不得删除执行历史 body=%s", w.Body.String())
	assert.True(t, runExists(), "被拒请求不得删掉 run 行")

	// admin:允许删除(200/204 均为收编口径)。
	w = ut.PerformRequest(histGuardEngine(authz.RoleAdmin).Engine,
		http.MethodPost, "/api/v1/sync/history/delete", delBody(),
		ut.Header{Key: "Content-Type", Value: "application/json"})
	assert.True(t, w.Code == http.StatusOK || w.Code == http.StatusNoContent,
		"admin 应可删除 code=%d body=%s", w.Code, w.Body.String())
	assert.False(t, runExists(), "admin 删除后 run 行应消失")
}
