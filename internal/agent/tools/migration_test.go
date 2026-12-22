package tools

import (
	"context"
	"encoding/json"
	"testing"

	oekiterrors "github.com/oekit/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	coremigration "github.com/yi-nology/git-ferry-core/migration"
	coremodel "github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/agent/tools/toolstest"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// ===== 工具注册 / schema / 危险分级 =====

type toolSchemaShape struct {
	Required []string
	Props    map[string]any
}

func toolSchema(t *testing.T, reg *Registry, name string) toolSchemaShape {
	t.Helper()
	tl := reg.ByName(name)
	require.NotNil(t, tl, "工具 %s 应已注册", name)
	info, err := tl.Info(context.Background())
	require.NoError(t, err)
	raw, err := json.Marshal(info)
	require.NoError(t, err)
	var blob struct {
		Name       string `json:"name"`
		Desc       string `json:"desc"`
		JSONSchema struct {
			Required   []string       `json:"required"`
			Properties map[string]any `json:"properties"`
		} `json:"json_schema"`
	}
	require.NoError(t, json.Unmarshal(raw, &blob), "schema JSON 解析失败: %s", raw)
	assert.Equal(t, name, blob.Name)
	assert.NotEmpty(t, blob.Desc, "工具 %s 应有描述", name)
	return toolSchemaShape{Required: blob.JSONSchema.Required, Props: blob.JSONSchema.Properties}
}

func TestMigrationToolSchemas(t *testing.T) {
	reg := NewRegistry(toolstest.NewMock())

	cases := []struct {
		tool     string
		required []string
		props    []string
	}{
		{"migration_list", nil, []string{"project_id", "offset", "limit"}},
		{"migration_get", []string{"campaign_id"}, nil},
		{"migration_create", []string{"name", "source_platform_id", "target_platform_id", "callback_url"},
			[]string{"description", "metadata_types", "seed_strategy", "project_id"}},
		{"migration_add_repo", []string{"campaign_id", "source_repo_key", "target_owner", "target_name"}, nil},
		{"migration_prepare", []string{"campaign_id"}, nil},
		{"migration_verify", []string{"campaign_id"}, nil},
		{"migration_cutover", []string{"campaign_id"}, nil},
		{"migration_rollback", []string{"campaign_id", "reason"}, nil},
		{"migration_parity", []string{"repo_id"}, nil},
		{"migration_waiver_add", []string{"repo_id", "category", "key", "reason"}, nil},
		{"migration_waiver_list", []string{"repo_id"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			shape := toolSchema(t, reg, tc.tool)
			assert.ElementsMatch(t, tc.required, shape.Required)
			for _, p := range tc.props {
				assert.Contains(t, shape.Props, p, "%s schema 应包含属性 %s", tc.tool, p)
			}
		})
	}

	// 只读工具不该带写参数(reason/category 等写豁免字段)。
	for _, name := range []string{"migration_list", "migration_get", "migration_parity", "migration_waiver_list"} {
		shape := toolSchema(t, reg, name)
		assert.NotContains(t, shape.Props, "reason", "%s 是只读工具,不该有 reason 写参数", name)
		assert.NotContains(t, shape.Props, "category", "%s 是只读工具,不该有 category 写参数", name)
	}
}

func TestMigrationToolDangerClassification(t *testing.T) {
	reg := NewRegistry(toolstest.NewMock())
	for _, name := range []string{
		"migration_create", "migration_add_repo", "migration_prepare", "migration_verify",
		"migration_cutover", "migration_rollback", "migration_waiver_add",
	} {
		assert.True(t, reg.IsDanger(name), "%s 是写/危险工具,应标为危险", name)
		assert.True(t, IsDangerTool(name), "danger catalog 应包含 %s", name)
	}
	for _, name := range []string{"migration_list", "migration_get", "migration_parity", "migration_waiver_list"} {
		assert.False(t, reg.IsDanger(name), "%s 是只读工具,不该标为危险", name)
		assert.False(t, IsDangerTool(name), "danger catalog 不该包含 %s", name)
	}
}

// ===== 只读:list / get / parity / waiver_list =====

func TestMigrationList(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{
		{ID: 1, ProjectID: 2, Key: "mig-a", Name: "活动A", Phase: "prepare"},
		{ID: 2, ProjectID: 2, Key: "mig-b", Name: "活动B", Phase: "dual_write"},
		{ID: 3, ProjectID: 3, Key: "mig-c", Name: "活动C", Phase: "prepare"},
	}
	reg := NewRegistry(m)

	// 只读角色(缺省 readonly)即可调用只读工具。
	out, err := reg.ByName("migration_list").InvokableRun(context.Background(),
		`{"project_id":2,"offset":0,"limit":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"key":"mig-a"`)
	assert.NotContains(t, out, `"key":"mig-c"`, "按 project_id 过滤")
	assert.Contains(t, out, `"total":2`)
	assert.Contains(t, out, `"truncated":true`, "还有更多必须显式告知")
	assert.Equal(t, uint(2), m.MigrationListProjectID)
	assert.Equal(t, 0, m.MigrationListOffset)
	assert.Equal(t, 1, m.MigrationListLimit)

	// 翻页取第二页。
	out, err = reg.ByName("migration_list").InvokableRun(context.Background(),
		`{"project_id":2,"offset":1,"limit":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"key":"mig-b"`)
	assert.NotContains(t, out, `"truncated":true`)

	// limit 上限 100 / 负 offset 归零。
	_, err = reg.ByName("migration_list").InvokableRun(context.Background(), `{"offset":-5,"limit":999}`)
	require.NoError(t, err)
	assert.Equal(t, 0, m.MigrationListOffset)
	assert.Equal(t, 100, m.MigrationListLimit)
}

func TestMigrationGet(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{
		ID: 1, ProjectID: 2, Key: "mig-a", Name: "迁移A", Phase: "dual_write",
		Policy: `{"metadata_types":["label"],"seed_strategy":"api_replay"}`,
	}}
	m.MigrationRepos = []*corebridge.MigrationRepo{{
		ID: 10, CampaignID: 1, SourceRepoKey: "src/app", TargetOwner: "dst", TargetName: "app",
		State:  "dual_write",
		Parity: `{"generated_at":"2026-12-21T00:00:00Z","passed":true,"checks":[{"category":"refs","key":"src/app","status":"pass"}],"warnings":["w1"]}`,
	}}
	m.MigrationRuns = []*coremodel.MigrationRun{
		{ID: 7, CampaignID: 1, Kind: "verify", Status: "success", Summary: "ok"},
	}
	reg := NewRegistry(m)

	out, err := reg.ByName("migration_get").InvokableRun(context.Background(), `{"campaign_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"name":"迁移A"`)
	assert.Contains(t, out, `"source_repo_key":"src/app"`)
	assert.Contains(t, out, `"recent_runs"`)
	assert.Contains(t, out, `"kind":"verify"`)
	assert.Contains(t, out, `"passed":true`, "parity 摘要")
	assert.Contains(t, out, `"warning_count":1`)
	assert.Contains(t, out, `"metadata_types":["label"]`, "policy 解析为对象")

	// 未找到 → found=false(不伪装成查询失败)。
	out, err = reg.ByName("migration_get").InvokableRun(context.Background(), `{"campaign_id":99}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"found":false`)

	// 缺必填参数。
	out, err = reg.ByName("migration_get").InvokableRun(context.Background(), `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, "campaign_id")
}

func TestMigrationParity(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationRepos = []*corebridge.MigrationRepo{{ID: 10, CampaignID: 1}}
	m.MigrationParity = &coremigration.ParityReport{
		Passed:   false,
		Blocking: []string{"release/src/app:v1: title mismatch"},
	}
	reg := NewRegistry(m)

	out, err := reg.ByName("migration_parity").InvokableRun(context.Background(), `{"repo_id":10}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"repo_id":10`)
	assert.Contains(t, out, `"passed":false`)
	assert.Contains(t, out, `"blocking"`)
	assert.Equal(t, uint(10), m.MigrationParityRepoID)

	// 未找到仓库对 → found=false。
	m.MigrationParity = nil
	out, err = reg.ByName("migration_parity").InvokableRun(context.Background(), `{"repo_id":99}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"found":false`)

	// 缺必填参数。
	out, err = reg.ByName("migration_parity").InvokableRun(context.Background(), `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, "repo_id")

	// 尚无 parity 报告 → 错误负载。
	m.MigrationParityErr = oekiterrors.New("no parity report recorded yet")
	out, err = reg.ByName("migration_parity").InvokableRun(context.Background(), `{"repo_id":10}`)
	require.NoError(t, err)
	assert.Contains(t, out, "no parity report recorded yet")
}

func TestMigrationWaiverList(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationRepos = []*corebridge.MigrationRepo{{ID: 10, CampaignID: 1}}
	m.MigrationWaivers = []*corebridge.MigrationWaiver{
		{ID: 1, RepoID: 10, CampaignID: 1, Category: "label", Key: "src/app:bug", Reason: "已确认", WaivedBy: "alice"},
		{ID: 2, RepoID: 20, Category: "label", Key: "other", Reason: "x", WaivedBy: "bob"},
	}
	reg := NewRegistry(m)

	out, err := reg.ByName("migration_waiver_list").InvokableRun(context.Background(), `{"repo_id":10}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"total":1`)
	assert.Contains(t, out, `"key":"src/app:bug"`)
	assert.Contains(t, out, `"waived_by":"alice"`)
	assert.NotContains(t, out, `"other"`, "只列指定仓库对的豁免")

	out, err = reg.ByName("migration_waiver_list").InvokableRun(context.Background(), `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, "repo_id")
}

// ===== 写:create / add_repo / prepare / verify / cutover / rollback / waiver_add =====

func adminMigrationCtx(sc *fakeScope) context.Context {
	return WithScope(authz.WithRole(context.Background(), authz.RoleAdmin), sc)
}

// runConfirmedMigrationTool 走完「首次调用登记确认 → 标记已确认 → 再次调用执行」。
func TestMigrationCreate_ValidationAndConfirm(t *testing.T) {
	m := toolstest.NewMock()
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)

	// 缺必填(无 target_platform_id) → 不进入确认链路。
	out, err := reg.ByName("migration_create").InvokableRun(ctx,
		`{"name":"x","source_platform_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "target_platform_id")
	assert.False(t, sc.pendingSet, "参数非法不该弹确认")
	assert.Nil(t, m.MigrationCreateReq)

	// 同平台 → 拒绝。
	out, err = reg.ByName("migration_create").InvokableRun(ctx,
		`{"name":"x","source_platform_id":1,"target_platform_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "不能相同")

	// 非法元数据类型 → 拒绝。
	out, err = reg.ByName("migration_create").InvokableRun(ctx,
		`{"name":"x","source_platform_id":1,"target_platform_id":2,"metadata_types":["bogus"]}`)
	require.NoError(t, err)
	assert.Contains(t, out, "bogus")

	// 不支持的 seed_strategy → 拒绝。
	out, err = reg.ByName("migration_create").InvokableRun(ctx,
		`{"name":"x","source_platform_id":1,"target_platform_id":2,"seed_strategy":"gitlab_native_import"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "seed_strategy")

	// 缺 callback_url → 拒绝(避免建出永远无法 prepare 的活动)。
	out, err = reg.ByName("migration_create").InvokableRun(ctx,
		`{"name":"x","source_platform_id":1,"target_platform_id":2}`)
	require.NoError(t, err)
	assert.Contains(t, out, "callback_url")
	assert.False(t, sc.pendingSet, "参数非法不该弹确认")

	// 合法请求:先确认,确认后执行。
	args := `{"name":"搬迁1","description":"desc","source_platform_id":1,"target_platform_id":2,` +
		`"callback_url":"https://cb.example/hook","metadata_types":["label","issue","issue_comment"],` +
		`"seed_strategy":"api_replay","project_id":2}`
	out, err = reg.ByName("migration_create").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.Nil(t, m.MigrationCreateReq, "未确认前不得创建")

	sc.MarkConsumed("migration_create", args)
	out, err = reg.ByName("migration_create").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"key":"mig-test"`)
	require.NotNil(t, m.MigrationCreateReq)
	assert.Equal(t, uint(2), m.MigrationCreateReq.ProjectID)
	assert.Equal(t, "搬迁1", m.MigrationCreateReq.Name)
	assert.Equal(t, "desc", m.MigrationCreateReq.Description)
	assert.Equal(t, uint(1), m.MigrationCreateReq.SourcePlatformID)
	assert.Equal(t, uint(2), m.MigrationCreateReq.TargetPlatformID)
	assert.Equal(t, "https://cb.example/hook", m.MigrationCreateReq.CallbackURL)
	assert.Equal(t, []string{"label", "issue", "issue_comment"}, m.MigrationCreateReq.MetadataTypes)
	assert.Equal(t, "api_replay", m.MigrationCreateReq.SeedStrategy)
}

func TestMigrationAddRepo_ValidationAndConfirm(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2, Key: "mig-a"}}
	m.Repos = []*corebridge.Repo{{Key: "src/app", ProjectID: 2}, {Key: "src/dup", ProjectID: 2}}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)

	out, err := reg.ByName("migration_add_repo").InvokableRun(ctx, `{"campaign_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "source_repo_key")
	assert.Nil(t, m.MigrationAddRepoReq)

	args := `{"campaign_id":1,"source_repo_key":"src/app","target_owner":"dst","target_name":"app"}`
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.Nil(t, m.MigrationAddRepoReq, "未确认前不得添加")

	sc.MarkConsumed("migration_add_repo", args)
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"state":"pending"`)
	assert.Contains(t, out, `"target_repo_key":"dst/app"`)
	require.NotNil(t, m.MigrationAddRepoReq)
	assert.Equal(t, "src/app", m.MigrationAddRepoReq.SourceRepoKey)
	assert.Equal(t, "dst", m.MigrationAddRepoReq.TargetOwner)
	assert.Equal(t, "app", m.MigrationAddRepoReq.TargetName)
	assert.Equal(t, uint(1), m.MigrationAddRepoCampaign)

	// core 错误透传。
	m.MigrationRepoErr = oekiterrors.New("source repo already exists in this campaign")
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx,
		`{"campaign_id":1,"source_repo_key":"src/app","target_owner":"dst","target_name":"app"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"confirmation_required"`, "同参再次调用仍需重新确认")

	// 新参数触发失败路径:确认后 core 报错。
	args2 := `{"campaign_id":1,"source_repo_key":"src/dup","target_owner":"dst","target_name":"dup"}`
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx, args2)
	require.NoError(t, err)
	require.Contains(t, out, "confirmation_required")
	sc.MarkConsumed("migration_add_repo", args2)
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx, args2)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"failed"`)
	assert.Contains(t, out, "already exists")
}

func TestMigrationAddRepo_UnknownSourceRepoFailsClosed(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)
	out, err := reg.ByName("migration_add_repo").InvokableRun(ctx,
		`{"campaign_id":1,"source_repo_key":"src/missing","target_owner":"dst","target_name":"app"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"failed"`)
	assert.Contains(t, out, "源仓库不存在")
	assert.False(t, sc.pendingSet, "未知源仓库应在确认前被拒绝")
	assert.Nil(t, m.MigrationAddRepoReq)
}

func TestMigrationPrepareVerify_ConfirmAndReport(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	m.MigrationPrepareReport = &coremigration.PrepareReport{
		CampaignID: 1, Passed: true,
		Repos: []coremigration.PrepareRepoReport{{RepoID: 10, SourceRepoKey: "src/app", Seeded: true}},
	}
	m.MigrationVerifyReport = &coremigration.ParityReport{
		Passed: true, Checks: []coremigration.Check{{Category: "refs", Key: "src/app", Status: "pass"}},
	}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)

	// prepare:未确认不得执行,确认后返回报告顶层字段。
	args := `{"campaign_id":1}`
	out, err := reg.ByName("migration_prepare").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.False(t, m.MigrationPrepareCalled)

	sc.MarkConsumed("migration_prepare", args)
	out, err = reg.ByName("migration_prepare").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"passed":true`)
	assert.Contains(t, out, `"seeded":true`)
	assert.True(t, m.MigrationPrepareCalled)
	assert.Equal(t, uint(1), m.MigrationPrepareCampaign)

	// verify:同样有确认闸门。
	out, err = reg.ByName("migration_verify").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.False(t, m.MigrationVerifyCalled)

	sc.MarkConsumed("migration_verify", args)
	out, err = reg.ByName("migration_verify").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"passed":true`)
	assert.Contains(t, out, `"checks"`)
	assert.True(t, m.MigrationVerifyCalled)

	// 报告失败时 status 必须反映失败,不能伪装 ok。
	m.MigrationPrepareReport = &coremigration.PrepareReport{CampaignID: 1, Passed: false}
	argsFail := `{"campaign_id":2}`
	m.MigrationCampaigns = append(m.MigrationCampaigns, &corebridge.MigrationCampaign{ID: 2, ProjectID: 2})
	sc.MarkConsumed("migration_prepare", argsFail)
	out, err = reg.ByName("migration_prepare").InvokableRun(ctx, argsFail)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"failed"`)
	assert.Contains(t, out, `"passed":false`)

	// 缺 campaign_id → 参数错误且不弹确认。
	out, err = reg.ByName("migration_prepare").InvokableRun(adminMigrationCtx(&fakeScope{}), `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, "campaign_id")
}

func TestMigrationCutover_ConfirmationGate(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	m.MigrationCutoverReport = &coremigration.CutoverReport{
		CampaignID: 1, Completed: true,
		Repos: []coremigration.CutoverRepoReport{{RepoID: 10, Frozen: true, TargetWritable: true}},
	}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)
	args := `{"campaign_id":1}`

	// ① 未确认:只登记待确认,绝不执行 cutover(冻结源仓)。
	out, err := reg.ByName("migration_cutover").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"confirmation_required"`)
	assert.False(t, m.MigrationCutoverCalled, "未确认前不得执行 cutover")
	assert.Equal(t, "migration_cutover", sc.lastTool)
	assert.Equal(t, "tok123", sc.lastToken)

	// ② 确认后(handler 标记已消费)同参再次调用 → 执行并返回报告。
	sc.MarkConsumed("migration_cutover", args)
	out, err = reg.ByName("migration_cutover").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"completed":true`)
	assert.Contains(t, out, `"frozen":true`)
	assert.True(t, m.MigrationCutoverCalled)
	assert.Equal(t, uint(1), m.MigrationCutoverCampaign)

	// ③ 无会话上下文(如未注入 scope)→ 拒绝执行。
	m2 := toolstest.NewMock()
	m2.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	reg2 := NewRegistry(m2)
	out, err = reg2.ByName("migration_cutover").InvokableRun(
		authz.WithRole(context.Background(), authz.RoleAdmin), args)
	require.NoError(t, err)
	assert.Contains(t, out, "没有会话上下文")
	assert.False(t, m2.MigrationCutoverCalled)

	// ④ 只读角色 → forbidden。
	out, err = reg2.ByName("migration_cutover").InvokableRun(
		WithScope(authz.WithRole(context.Background(), authz.RoleReadonly), &fakeScope{}), args)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.False(t, m2.MigrationCutoverCalled)

	// ⑤ 缺 campaign_id → 参数错误,不登记确认。
	sc3 := &fakeScope{}
	out, err = reg.ByName("migration_cutover").InvokableRun(adminMigrationCtx(sc3), `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, "campaign_id")
	assert.False(t, sc3.pendingSet)
}

func TestMigrationRollback(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	ctx := adminMigrationCtx(sc)

	// reason 必填。
	out, err := reg.ByName("migration_rollback").InvokableRun(ctx, `{"campaign_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "reason")
	assert.False(t, m.MigrationRollbackCalled)

	args := `{"campaign_id":1,"reason":"窗口取消,回退双写"}`
	out, err = reg.ByName("migration_rollback").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.False(t, m.MigrationRollbackCalled)

	sc.MarkConsumed("migration_rollback", args)
	out, err = reg.ByName("migration_rollback").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"success":true`)
	assert.True(t, m.MigrationRollbackCalled)
	assert.Equal(t, uint(1), m.MigrationRollbackCampaign)
	assert.Equal(t, "窗口取消,回退双写", m.MigrationRollbackReason)

	// core 回滚失败透传。
	m.MigrationRollbackErr = oekiterrors.New("cannot rollback campaign in phase completed")
	args2 := `{"campaign_id":1,"reason":"again"}`
	out, err = reg.ByName("migration_rollback").InvokableRun(ctx, args2)
	require.NoError(t, err)
	require.Contains(t, out, "confirmation_required")
	sc.MarkConsumed("migration_rollback", args2)
	out, err = reg.ByName("migration_rollback").InvokableRun(ctx, args2)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"failed"`)
	assert.Contains(t, out, "cannot rollback")
}

func TestMigrationWaiverAdd(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	m.MigrationRepos = []*corebridge.MigrationRepo{{ID: 10, CampaignID: 1}}
	reg := NewRegistry(m)
	sc := &fakeScope{}
	// 有 Principal 时 waived_by 取主体用户名。
	p := authz.Principal{UserID: 7, Username: "alice", Role: authz.RoleAdmin}
	ctx := WithScope(authz.WithPrincipal(authz.WithRole(context.Background(), authz.RoleAdmin), p), sc)

	// 缺必填 → 参数错误且不弹确认。
	out, err := reg.ByName("migration_waiver_add").InvokableRun(ctx,
		`{"repo_id":10,"category":"release","key":"src/app:v1"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "reason")
	assert.False(t, sc.pendingSet)

	// 禁止豁免类别 → 本地拒绝,不进入确认链路。
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx,
		`{"repo_id":10,"category":"iid","key":"src/app:1","reason":"nope"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "不允许豁免")
	assert.False(t, sc.pendingSet)

	args := `{"repo_id":10,"category":"release","key":"src/app:v1.0.0","reason":"标题差异已确认"}`
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	assert.False(t, m.MigrationWaiverCalled)

	sc.MarkConsumed("migration_waiver_add", args)
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, `"status":"ok"`)
	assert.Contains(t, out, `"waived_by":"alice"`)
	assert.True(t, m.MigrationWaiverCalled)
	assert.Equal(t, uint(10), m.MigrationWaiverRepoID)
	assert.Equal(t, "release", m.MigrationWaiverCategory)
	assert.Equal(t, "src/app:v1.0.0", m.MigrationWaiverKey)
	assert.Equal(t, "标题差异已确认", m.MigrationWaiverReason)
	assert.Equal(t, "alice", m.MigrationWaiverWaivedBy)

	// 无 Principal 时 waived_by 记 "agent"。
	m2 := toolstest.NewMock()
	m2.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	m2.MigrationRepos = []*corebridge.MigrationRepo{{ID: 10, CampaignID: 1}}
	reg2 := NewRegistry(m2)
	sc2 := &fakeScope{}
	ctx2 := adminMigrationCtx(sc2)
	args2 := `{"repo_id":10,"category":"label","key":"k","reason":"r"}`
	out, err = reg2.ByName("migration_waiver_add").InvokableRun(ctx2, args2)
	require.NoError(t, err)
	require.Contains(t, out, "confirmation_required")
	sc2.MarkConsumed("migration_waiver_add", args2)
	out, err = reg2.ByName("migration_waiver_add").InvokableRun(ctx2, args2)
	require.NoError(t, err)
	assert.Contains(t, out, `"waived_by":"agent"`)
	assert.Equal(t, "agent", m2.MigrationWaiverWaivedBy)
}

// ===== 项目作用域 / 归档冻结 / 跨项目守卫 =====

func TestMigrationTools_ProjectScope(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{
		{ID: 1, ProjectID: 2},
		{ID: 2, ProjectID: 3},
	}
	m.MigrationRepos = []*corebridge.MigrationRepo{
		{ID: 10, CampaignID: 1},
		{ID: 20, CampaignID: 2},
	}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	// cutover:项目 2 内 operator 走到确认;项目 3 被拒。
	out, err := reg.ByName("migration_cutover").InvokableRun(ctx, `{"campaign_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	out, err = reg.ByName("migration_cutover").InvokableRun(ctx, `{"campaign_id":2}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "项目 3")
	assert.False(t, m.MigrationCutoverCalled)

	// prepare / verify 同一套项目判定。
	for _, tool := range []string{"migration_prepare", "migration_verify"} {
		out, err = reg.ByName(tool).InvokableRun(ctx, `{"campaign_id":1}`)
		require.NoError(t, err)
		assert.Contains(t, out, "confirmation_required", tool)
		out, err = reg.ByName(tool).InvokableRun(ctx, `{"campaign_id":2}`)
		require.NoError(t, err)
		assert.Contains(t, out, "forbidden", tool)
	}

	// waiver_add:repo -> campaign -> 项目判定。
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx,
		`{"repo_id":10,"category":"label","key":"k","reason":"r"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx,
		`{"repo_id":20,"category":"label","key":"k","reason":"r"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")

	// 归档项目冻结写操作。
	m.ArchivedProjects = map[uint]bool{2: true}
	out, err = reg.ByName("migration_waiver_add").InvokableRun(ctx,
		`{"repo_id":10,"category":"label","key":"k","reason":"r"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "归档")
	m.ArchivedProjects = nil

	// 全局 readonly 且无项目授权 → 写工具被拒。
	roCtx := WithScope(authz.WithPrincipal(context.Background(), authz.Principal{
		Role: authz.RoleReadonly, Source: "session",
	}), &fakeScope{})
	out, err = reg.ByName("migration_cutover").InvokableRun(roCtx, `{"campaign_id":1}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
}

func TestMigrationAddRepo_CrossProjectSourceGuard(t *testing.T) {
	m := toolstest.NewMock()
	m.MigrationCampaigns = []*corebridge.MigrationCampaign{{ID: 1, ProjectID: 2}}
	m.Repos = []*corebridge.Repo{
		{Key: "src/a", ProjectID: 2},
		{Key: "src/b", ProjectID: 3},
	}
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	// 源仓库与活动同项目 → 通过项目闸门进入确认。
	out, err := reg.ByName("migration_add_repo").InvokableRun(ctx,
		`{"campaign_id":1,"source_repo_key":"src/a","target_owner":"dst","target_name":"a"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")

	// 源仓库属于别的项目 → 拒绝(持有活动项目写权限不得拉入别的项目的仓库)。
	out, err = reg.ByName("migration_add_repo").InvokableRun(ctx,
		`{"campaign_id":1,"source_repo_key":"src/b","target_owner":"dst","target_name":"b"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "项目 3")
}

func TestMigrationCreate_ProjectScope(t *testing.T) {
	m := toolstest.NewMock()
	reg := NewRegistry(m)
	ctx := projectOperatorCtx(map[uint]authz.Role{2: authz.RoleOperator})

	args := `{"name":"mig","source_platform_id":1,"target_platform_id":2,"callback_url":"https://cb.example/hook","project_id":2}`
	out, err := reg.ByName("migration_create").InvokableRun(ctx, args)
	require.NoError(t, err)
	assert.Contains(t, out, "confirmation_required")

	argsOther := `{"name":"mig","source_platform_id":1,"target_platform_id":2,"callback_url":"https://cb.example/hook","project_id":3}`
	out, err = reg.ByName("migration_create").InvokableRun(ctx, argsOther)
	require.NoError(t, err)
	assert.Contains(t, out, "forbidden")
	assert.Contains(t, out, "项目 3")
	assert.Nil(t, m.MigrationCreateReq)
}
