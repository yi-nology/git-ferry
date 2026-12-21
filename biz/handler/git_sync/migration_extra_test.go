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
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// migrationOpsEngine 只挂搬迁运维端点(仓库对列表 + 豁免),并注入测试主体。
func migrationOpsEngine(role authz.Role) *hertzserver.Hertz {
	h := hertzserver.Default()
	inject := func(ctx context.Context, c *app.RequestContext) {
		SetPrincipal(c, authz.Principal{UserID: 1, Username: "mig-tester", Role: role, Source: "test"})
		c.Next(ctx)
	}
	h.GET("/api/v1/migration/repos", inject, ListMigrationRepos)
	h.GET("/api/v1/migration/waivers", inject, ListMigrationWaivers)
	h.GET("/api/v1/migration/parity", inject, GetMigrationParity)
	h.POST("/api/v1/migration/waiver", inject, ProjectWriteGuard(), AddMigrationWaiver)
	h.POST("/api/v1/migration/waiver/delete", inject, ProjectWriteGuard(), DeleteMigrationWaiver)
	return h
}

// seedMigrationHTTPFixture 用 core service 建一套最小搬迁脚手架(源/目标 GitLab 平台、
// 源仓、活动、仓库对)。key/name 带纳秒后缀,避免与同进程其它用例撞唯一索引。
func seedMigrationHTTPFixture(t *testing.T) (*model.MigrationCampaign, *model.MigrationRepo) {
	t.Helper()
	svc := GetSyncService()
	require.NotNil(t, svc)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	srcPlat := &corebridge.Platform{
		Key:  fmt.Sprintf("mig-http-src-%d", suffix),
		Name: "mig-http-src", Type: model.PlatformTypeGitLab,
		InstanceURL: "old.gitlab.example", APIURL: "https://old.gitlab.example/api/v4",
	}
	require.NoError(t, svc.CreatePlatform(ctx, srcPlat))
	tgtPlat := &corebridge.Platform{
		Key:  fmt.Sprintf("mig-http-tgt-%d", suffix),
		Name: "mig-http-tgt", Type: model.PlatformTypeGitLab,
		InstanceURL: "new.gitlab.example", APIURL: "https://new.gitlab.example/api/v4",
	}
	require.NoError(t, svc.CreatePlatform(ctx, tgtPlat))

	srcRepo, err := svc.CreateRepo(ctx, &corebridge.CreateRepoRequest{
		ProjectID:  corebridge.DefaultProjectID,
		Name:       fmt.Sprintf("mig-http-repo-%d", suffix),
		RemoteURL:  "https://old.gitlab.example/src-group/app.git",
		PlatformID: srcPlat.ID,
	})
	require.NoError(t, err)

	camp, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID:        corebridge.DefaultProjectID,
		Name:             fmt.Sprintf("mig-http-%d", suffix),
		SourcePlatformID: srcPlat.ID,
		TargetPlatformID: tgtPlat.ID,
	})
	require.NoError(t, err)

	mr, err := svc.AddMigrationRepo(ctx, camp.ID, &model.AddMigrationRepoRequest{
		SourceRepoKey: srcRepo.Key, TargetOwner: "dst-group", TargetName: "app",
	})
	require.NoError(t, err)
	return camp, mr
}

func TestListMigrationRepos_HTTP(t *testing.T) {
	camp, mr := seedMigrationHTTPFixture(t)
	h := migrationOpsEngine(authz.RoleReadonly)

	w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/migration/repos", nil)
	require.Equal(t, http.StatusBadRequest, w.Code, "missing campaign_id must 400 body=%s", w.Body.String())

	w = ut.PerformRequest(h.Engine, http.MethodGet,
		fmt.Sprintf("/api/v1/migration/repos?campaign_id=%d", camp.ID), nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	var env struct {
		Code int `json:"code"`
		Data struct {
			List  []map[string]any `json:"list"`
			Total int              `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), "body=%s", w.Body.String())
	require.Equal(t, 200, env.Code)
	require.Equal(t, 1, env.Data.Total)
	require.Len(t, env.Data.List, 1)
	require.Equal(t, float64(mr.ID), env.Data.List[0]["id"])
	require.Equal(t, mr.SourceRepoKey, env.Data.List[0]["source_repo_key"])
	require.Equal(t, "dst-group", env.Data.List[0]["target_owner"])

	w = ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/migration/repos?campaign_id=99999999", nil)
	require.Equal(t, http.StatusNotFound, w.Code, "unknown campaign must 404 body=%s", w.Body.String())
}

func TestMigrationWaiverEndpoints_HTTP(t *testing.T) {
	camp, mr := seedMigrationHTTPFixture(t)
	readOnly := migrationOpsEngine(authz.RoleReadonly)
	operator := migrationOpsEngine(authz.RoleOperator)

	// --- list: 必填校验 + 不存在仓库 404 + 授权链路 ---
	w := ut.PerformRequest(readOnly.Engine, http.MethodGet, "/api/v1/migration/waivers", nil)
	require.Equal(t, http.StatusBadRequest, w.Code, "missing repo_id must 400 body=%s", w.Body.String())

	w = ut.PerformRequest(readOnly.Engine, http.MethodGet, "/api/v1/migration/waivers?repo_id=99999999", nil)
	require.Equal(t, http.StatusNotFound, w.Code, "unknown repo must 404 body=%s", w.Body.String())

	w = ut.PerformRequest(readOnly.Engine, http.MethodGet,
		fmt.Sprintf("/api/v1/migration/waivers?repo_id=%d", mr.ID), nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	var listEnv struct {
		Code int `json:"code"`
		Data struct {
			List  []map[string]any `json:"list"`
			Total int              `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listEnv), "body=%s", w.Body.String())
	require.Equal(t, 200, listEnv.Code)
	require.Equal(t, 0, listEnv.Data.Total)
	require.Empty(t, listEnv.Data.List)

	// --- add: 必填校验 / 写权限 / 成功 / 禁止类别 ---
	addPath := "/api/v1/migration/waiver"
	code, _, _ := postData(t, operator, addPath, `{"repo_id":0,"category":"issue","key":"k","reason":"r"}`)
	require.Equal(t, http.StatusBadRequest, code, "missing repo_id must 400")

	code, _, _ = postData(t, readOnly, addPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"issue","key":"src/app:1","reason":"accepted"}`, mr.ID))
	require.Equal(t, http.StatusForbidden, code, "readonly cannot add waiver")

	code, msg, data := postData(t, operator, addPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"issue","key":"src/app:1","reason":"accepted drift"}`, mr.ID))
	require.Equal(t, http.StatusOK, code, "msg=%s data=%s", msg, data)
	var addEnv struct {
		Waiver struct {
			ID         uint   `json:"id"`
			CampaignID uint   `json:"campaign_id"`
			RepoID     uint   `json:"repo_id"`
			Category   string `json:"category"`
			Key        string `json:"key"`
			Reason     string `json:"reason"`
			WaivedBy   string `json:"waived_by"`
		} `json:"waiver"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &addEnv), "data=%s", data)
	require.NotZero(t, addEnv.Waiver.ID)
	require.Equal(t, camp.ID, addEnv.Waiver.CampaignID)
	require.Equal(t, mr.ID, addEnv.Waiver.RepoID)
	require.Equal(t, "issue", addEnv.Waiver.Category)
	require.Equal(t, "src/app:1", addEnv.Waiver.Key)
	require.Equal(t, "accepted drift", addEnv.Waiver.Reason)
	require.Equal(t, "mig-tester", addEnv.Waiver.WaivedBy)

	code, _, _ = postData(t, operator, addPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"mapping","key":"label/bug","reason":"nope"}`, mr.ID))
	require.Equal(t, http.StatusBadRequest, code, "mapping waiver must be rejected as validation error")

	// list 能看到刚登记的豁免
	w = ut.PerformRequest(readOnly.Engine, http.MethodGet,
		fmt.Sprintf("/api/v1/migration/waivers?repo_id=%d", mr.ID), nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listEnv), "body=%s", w.Body.String())
	require.Equal(t, 1, listEnv.Data.Total)
	require.Len(t, listEnv.Data.List, 1)
	require.Equal(t, "src/app:1", listEnv.Data.List[0]["key"])

	// --- delete: 必填校验 / 写权限 / 成功 ---
	delPath := "/api/v1/migration/waiver/delete"
	code, _, _ = postData(t, operator, delPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"issue"}`, mr.ID))
	require.Equal(t, http.StatusBadRequest, code, "missing key must 400")

	code, _, _ = postData(t, readOnly, delPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"issue","key":"src/app:1"}`, mr.ID))
	require.Equal(t, http.StatusForbidden, code, "readonly cannot delete waiver")

	code, msg, data = postData(t, operator, delPath,
		fmt.Sprintf(`{"repo_id":%d,"category":"issue","key":"src/app:1"}`, mr.ID))
	require.Equal(t, http.StatusOK, code, "msg=%s data=%s", msg, data)
	require.JSONEq(t, `{"success":true}`, data)

	w = ut.PerformRequest(readOnly.Engine, http.MethodGet,
		fmt.Sprintf("/api/v1/migration/waivers?repo_id=%d", mr.ID), nil)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listEnv), "body=%s", w.Body.String())
	require.Equal(t, 0, listEnv.Data.Total)
}

func TestGetMigrationParity_HTTP(t *testing.T) {
	_, mr := seedMigrationHTTPFixture(t)
	readOnly := migrationOpsEngine(authz.RoleReadonly)

	w := ut.PerformRequest(readOnly.Engine, http.MethodGet, "/api/v1/migration/parity", nil)
	require.Equal(t, http.StatusBadRequest, w.Code, "missing repo_id must 400 body=%s", w.Body.String())

	w = ut.PerformRequest(readOnly.Engine, http.MethodGet, "/api/v1/migration/parity?repo_id=99999999", nil)
	require.Equal(t, http.StatusNotFound, w.Code, "unknown repo must 404 body=%s", w.Body.String())

	// 仓库对存在但尚未跑过校验:权限链通过后由 core 返回 400(no parity report recorded yet)。
	w = ut.PerformRequest(readOnly.Engine, http.MethodGet,
		fmt.Sprintf("/api/v1/migration/parity?repo_id=%d", mr.ID), nil)
	require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
	require.Contains(t, w.Body.String(), "no parity report recorded yet")
}
