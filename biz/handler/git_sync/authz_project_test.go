package git_sync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	hertzserver "github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// projectTestEngine 以 X-Test-User 选择预置主体，模拟鉴权中间件注入 Principal。
func projectTestEngine(principals map[string]authz.Principal) *hertzserver.Hertz {
	h := hertzserver.Default()
	inject := func(ctx context.Context, c *app.RequestContext) {
		p, ok := principals[string(c.GetHeader("X-Test-User"))]
		if !ok {
			c.JSON(http.StatusUnauthorized, map[string]string{"error": "unknown test principal"})
			c.Abort()
			return
		}
		SetPrincipal(c, p)
		c.Next(ctx)
	}
	h.POST("/api/v1/sync/task/create", inject, TaskCreate)
	h.POST("/api/v1/sync/task/update", inject, TaskUpdate)
	h.POST("/api/v1/projects/:id/move", inject, MoveProjectResource)
	return h
}

func doJSON(t *testing.T, h *hertzserver.Hertz, path, user, body string) (int, map[string]any) {
	t.Helper()
	w := ut.PerformRequest(h.Engine, http.MethodPost, path,
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"},
		ut.Header{Key: "X-Test-User", Value: user})
	var env map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), "body=%s", w.Body.String())
	return w.Code, env
}

// TestProjectIsolation_TaskWrite E2 验收：
// 项目 A operator 改不到项目 B 的任务；项目 B operator 可以；拒绝写审计留痕。
func TestProjectIsolation_TaskWrite(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	alice, err := svc.Auth().CreateUser(ctx, corebridge.CreateUserInput{
		Username: fmt.Sprintf("alice-%d", suffix), Password: "alice-password-1", Role: model.RoleReadonly,
	})
	require.NoError(t, err)
	bob, err := svc.Auth().CreateUser(ctx, corebridge.CreateUserInput{
		Username: fmt.Sprintf("bob-%d", suffix), Password: "bob-password-1", Role: model.RoleReadonly,
	})
	require.NoError(t, err)

	teamA, err := svc.ProjectAdmin().CreateProject(ctx,
		corebridge.CreateProjectInput{Key: fmt.Sprintf("team-a-%d", suffix), Name: "Team A"}, alice.ID)
	require.NoError(t, err)
	teamB, err := svc.ProjectAdmin().CreateProject(ctx,
		corebridge.CreateProjectInput{Key: fmt.Sprintf("team-b-%d", suffix), Name: "Team B"}, alice.ID)
	require.NoError(t, err)
	_, err = svc.ProjectAdmin().SetGrant(ctx, "user", alice.ID, teamA.ID, model.RoleOperator, alice.ID)
	require.NoError(t, err)
	_, err = svc.ProjectAdmin().SetGrant(ctx, "user", bob.ID, teamB.ID, model.RoleOperator, alice.ID)
	require.NoError(t, err)

	// 任务的目标仓库必须真实存在：创建时按目标仓库项目做跨项目写校验。
	repoA, err := svc.CreateRepo(ctx, &corebridge.CreateRepoRequest{
		Name:      fmt.Sprintf("target-a-%d", suffix),
		RemoteURL: fmt.Sprintf("https://github.com/example/target-a-%d.git", suffix),
		ProjectID: teamA.ID,
	})
	require.NoError(t, err)
	repoB, err := svc.CreateRepo(ctx, &corebridge.CreateRepoRequest{
		Name:      fmt.Sprintf("target-b-%d", suffix),
		RemoteURL: fmt.Sprintf("https://github.com/example/target-b-%d.git", suffix),
		ProjectID: teamB.ID,
	})
	require.NoError(t, err)

	principalFor := func(u *model.User) authz.Principal {
		global, projects, err := svc.Auth().EffectiveAccess(ctx, u.ID)
		require.NoError(t, err)
		p := authz.Principal{UserID: u.ID, Username: u.Username, Role: ParseRole(global), Source: "test"}
		p.Projects = make(map[uint]authz.Role, len(projects))
		for id, r := range projects {
			p.Projects[id] = ParseRole(r)
		}
		return p
	}
	principals := map[string]authz.Principal{
		"admin": {UserID: 1, Username: "test-admin", Role: authz.RoleAdmin, Source: "test"},
		"alice": principalFor(alice),
		"bob":   principalFor(bob),
	}
	h := projectTestEngine(principals)

	// 全局 admin 在 B 建任务。
	code, env := doJSON(t, h, "/api/v1/sync/task/create", "admin",
		fmt.Sprintf(`{"name":"b-task-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoB.Key, teamB.ID))
	require.Equal(t, http.StatusCreated, code, "env=%v", env)
	taskB, ok := env["data"].(map[string]any)["task"].(map[string]any)
	require.True(t, ok, "env=%v", env)
	keyB, _ := taskB["key"].(string)
	require.NotEmpty(t, keyB)

	// A 的 operator 改 B 的任务：403，且审计有 authz.deny。
	code, env = doJSON(t, h, "/api/v1/sync/task/update", "alice",
		fmt.Sprintf(`{"key":%q,"name":"hijacked"}`, keyB))
	require.Equal(t, http.StatusForbidden, code, "env=%v", env)
	logs, _, err := svc.ListOperations(ctx, 0, 20, &repository.OperationLogFilter{Action: "authz.deny"})
	require.NoError(t, err)
	found := false
	for _, lg := range logs {
		if lg.ResourceKey == keyB {
			found = true
			require.Equal(t, alice.ID, lg.ActorUserID)
			break
		}
	}
	require.True(t, found, "拒绝写必须落 authz.deny 审计")

	// B 的 operator 改 B 的任务：200。
	code, env = doJSON(t, h, "/api/v1/sync/task/update", "bob",
		fmt.Sprintf(`{"key":%q,"name":"renamed"}`, keyB))
	require.Equal(t, http.StatusOK, code, "env=%v", env)

	// A 的 operator 可以改 A 的任务。
	code, env = doJSON(t, h, "/api/v1/sync/task/create", "alice",
		fmt.Sprintf(`{"name":"a-task-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoA.Key, teamA.ID))
	require.Equal(t, http.StatusCreated, code, "env=%v", env)
	taskA, ok := env["data"].(map[string]any)["task"].(map[string]any)
	require.True(t, ok, "env=%v", env)
	keyA, _ := taskA["key"].(string)
	code, env = doJSON(t, h, "/api/v1/sync/task/update", "alice",
		fmt.Sprintf(`{"key":%q,"name":"a-renamed"}`, keyA))
	require.Equal(t, http.StatusOK, code, "env=%v", env)

	// 跨项目目标：A 的 operator 不能建「落在 A、写向 B 仓库」的任务。
	code, env = doJSON(t, h, "/api/v1/sync/task/create", "alice",
		fmt.Sprintf(`{"name":"cross-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoB.Key, teamA.ID))
	require.Equal(t, http.StatusForbidden, code, "env=%v", env)

	// 资源搬迁：源/目标都要 manage。A 的 operator 不是项目 admin，先被拒。
	code, env = doJSON(t, h, "/api/v1/sync/task/create", "admin",
		fmt.Sprintf(`{"name":"move-me-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoA.Key, teamA.ID))
	require.Equal(t, http.StatusCreated, code, "env=%v", env)
	moveTask, ok := env["data"].(map[string]any)["task"].(map[string]any)
	require.True(t, ok, "env=%v", env)
	moveKey, _ := moveTask["key"].(string)
	code, env = doJSON(t, h, fmt.Sprintf("/api/v1/projects/%d/move", teamA.ID), "alice",
		fmt.Sprintf(`{"resource_type":"task","identifier":%q,"target_project_id":%d}`, moveKey, teamB.ID))
	require.Equal(t, http.StatusForbidden, code, "env=%v", env)
	// 全局 admin 两边都 manage，可以搬；搬完 B 的 operator 可改。
	code, env = doJSON(t, h, fmt.Sprintf("/api/v1/projects/%d/move", teamA.ID), "admin",
		fmt.Sprintf(`{"resource_type":"task","identifier":%q,"target_project_id":%d}`, moveKey, teamB.ID))
	require.Equal(t, http.StatusOK, code, "env=%v", env)
	code, env = doJSON(t, h, "/api/v1/sync/task/update", "bob",
		fmt.Sprintf(`{"key":%q,"name":"moved-renamed"}`, moveKey))
	require.Equal(t, http.StatusOK, code, "env=%v", env)

	// 不存在的项目：创建直接拒绝（避免落一条无归属的孤儿资源）。
	code, env = doJSON(t, h, "/api/v1/sync/task/create", "admin",
		fmt.Sprintf(`{"name":"orphan-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoB.Key, teamB.ID+99999))
	require.Equal(t, http.StatusBadRequest, code, "env=%v", env)

	// 项目归档后冻结写操作：连全局 admin 也不能改归档项目里的任务。
	archived := model.ProjectStatusArchived
	_, err = svc.ProjectAdmin().UpdateProject(ctx, teamA.ID, corebridge.UpdateProjectInput{Status: &archived})
	require.NoError(t, err)
	code, env = doJSON(t, h, "/api/v1/sync/task/update", "admin",
		fmt.Sprintf(`{"key":%q,"name":"after-archive"}`, keyA))
	require.Equal(t, http.StatusForbidden, code, "env=%v", env)
	require.Contains(t, fmt.Sprint(env["message"]), "archived")
	code, env = doJSON(t, h, "/api/v1/sync/task/create", "admin",
		fmt.Sprintf(`{"name":"archived-create-%d","source_repo_key":"s","target_repo_key":%q,"project_id":%d}`, suffix, repoA.Key, teamA.ID))
	require.Equal(t, http.StatusForbidden, code, "env=%v", env)
}
