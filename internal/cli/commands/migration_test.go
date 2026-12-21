package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry/internal/cli/client"
	"github.com/yi-nology/git-ferry/internal/cli/cmdutil"
	"github.com/yi-nology/git-ferry/internal/cli/config"
)

// migrationSubCmd 取出搬迁命令组里的某个子命令。
func migrationSubCmd(t *testing.T, name string) *cobra.Command {
	t.Helper()
	root := newMigrationCmd()
	for _, c := range root.Commands() {
		if c.Name() == name {
			return c
		}
	}
	t.Fatalf("找不到子命令 %s", name)
	return nil
}

// migrationHandlers 按子命令名映射到执行体(用于表驱动请求/校验测试)。
var migrationHandlers = map[string]runFunc{
	"+list":          migrationList,
	"+get":           migrationGet,
	"+create":        migrationCreate,
	"+add-repo":      migrationAddRepo,
	"+repos":         migrationRepos,
	"+prepare":       migrationPrepare,
	"+verify":        migrationVerify,
	"+cutover":       migrationCutover,
	"+rollback":      migrationRollback,
	"+runs":          migrationRuns,
	"+parity":        migrationParity,
	"+waivers":       migrationWaivers,
	"+waiver-add":    migrationWaiverAdd,
	"+waiver-delete": migrationWaiverDelete,
}

type migrationRequest struct {
	method string
	path   string
	query  url.Values
	body   map[string]any
	hits   int
}

// newMigrationServer 起一个临时 HTTP server,记录收到的请求并返回成功信封。
func newMigrationServer(t *testing.T) (*httptest.Server, *migrationRequest) {
	t.Helper()
	got := &migrationRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.hits++
		got.method = r.Method
		got.path = r.URL.Path
		got.query = r.URL.Query()
		raw, _ := io.ReadAll(r.Body)
		got.body = nil
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &got.body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// TestMigrationCommandsRegistered 命令组与全部子命令必须注册在根命令上。
func TestMigrationCommandsRegistered(t *testing.T) {
	var migCmd *cobra.Command
	for _, c := range NewRootCmd().Commands() {
		if c.Name() == "migration" {
			migCmd = c
		}
	}
	require.NotNil(t, migCmd, "根命令应注册 migration")
	assert.Equal(t, "migration", migCmd.Use)
	assert.NotEmpty(t, migCmd.Short)
	assert.NotEmpty(t, migCmd.Long)

	have := map[string]bool{}
	for _, c := range migCmd.Commands() {
		have[c.Name()] = true
	}
	for _, want := range []string{
		"+list", "+get", "+create", "+add-repo", "+repos",
		"+prepare", "+verify", "+cutover", "+rollback",
		"+runs", "+parity", "+waivers", "+waiver-add", "+waiver-delete",
	} {
		assert.True(t, have[want], "migration 命令组缺少 %s", want)
	}
}

// TestMigrationFlagToRequest 钉住每个子命令的 HTTP 方法/路径/查询参数/请求体。
func TestMigrationFlagToRequest(t *testing.T) {
	oldYes := cmdutil.Yes
	cmdutil.Yes = true
	defer func() { cmdutil.Yes = oldYes }()

	cases := []struct {
		name      string
		verb      string
		set       map[string]string
		wantMeth  string
		wantPath  string
		wantQuery map[string]string
		wantBody  map[string]any
	}{
		{
			name:     "list",
			verb:     "+list",
			set:      map[string]string{"project-id": "3"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migrations",
			wantQuery: map[string]string{"project_id": "3"},
		},
		{
			name:     "list without project",
			verb:     "+list",
			wantMeth: http.MethodGet, wantPath: "/api/v1/migrations",
			wantQuery: map[string]string{},
		},
		{
			name:     "get",
			verb:     "+get",
			set:      map[string]string{"id": "9"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration",
			wantQuery: map[string]string{"id": "9"},
		},
		{
			name: "create",
			verb: "+create",
			set: map[string]string{
				"name": "prod-migration", "description": "旧 GitLab → 新 GitLab",
				"source-platform-id": "1", "target-platform-id": "2",
				"callback-url":   "https://ferry.example/api/webhook/receive/x",
				"metadata-types": "label, issue, release",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/create",
			wantBody: map[string]any{
				"name":               "prod-migration",
				"description":        "旧 GitLab → 新 GitLab",
				"source_platform_id": float64(1),
				"target_platform_id": float64(2),
				"callback_url":       "https://ferry.example/api/webhook/receive/x",
				"metadata_types":     []any{"label", "issue", "release"},
				"seed_strategy":      "api_replay",
			},
		},
		{
			name: "create with project and empty metadata",
			verb: "+create",
			set: map[string]string{
				"project-id": "5", "name": "git-only",
				"source-platform-id": "1", "target-platform-id": "2",
				"callback-url": "https://ferry.example/cb",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/create",
			wantBody: map[string]any{
				"project_id":         float64(5),
				"name":               "git-only",
				"description":        "",
				"source_platform_id": float64(1),
				"target_platform_id": float64(2),
				"callback_url":       "https://ferry.example/cb",
				"metadata_types":     []any{},
				"seed_strategy":      "api_replay",
			},
		},
		{
			name: "create with explicit seed strategy",
			verb: "+create",
			set: map[string]string{
				"name": "seeded", "source-platform-id": "1", "target-platform-id": "2",
				"callback-url":  "https://ferry.example/cb",
				"seed-strategy": "api_replay",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/create",
			wantBody: map[string]any{
				"name":               "seeded",
				"description":        "",
				"source_platform_id": float64(1),
				"target_platform_id": float64(2),
				"callback_url":       "https://ferry.example/cb",
				"metadata_types":     []any{},
				"seed_strategy":      "api_replay",
			},
		},
		{
			name: "add-repo",
			verb: "+add-repo",
			set: map[string]string{
				"campaign-id": "4", "source-repo-key": "gitlab/src/app",
				"target-owner": "dst-group", "target-name": "app",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/repo/add",
			wantBody: map[string]any{
				"campaign_id":     float64(4),
				"source_repo_key": "gitlab/src/app",
				"target_owner":    "dst-group",
				"target_name":     "app",
			},
		},
		{
			name:     "repos",
			verb:     "+repos",
			set:      map[string]string{"campaign-id": "4"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration/repos",
			wantQuery: map[string]string{"campaign_id": "4"},
		},
		{
			name:     "prepare",
			verb:     "+prepare",
			set:      map[string]string{"campaign-id": "4"},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/prepare",
			wantBody: map[string]any{"campaign_id": float64(4)},
		},
		{
			name:     "verify",
			verb:     "+verify",
			set:      map[string]string{"campaign-id": "4"},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/verify",
			wantBody: map[string]any{"campaign_id": float64(4)},
		},
		{
			name:     "cutover",
			verb:     "+cutover",
			set:      map[string]string{"campaign-id": "4"},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/cutover",
			wantBody: map[string]any{"campaign_id": float64(4)},
		},
		{
			name:     "rollback",
			verb:     "+rollback",
			set:      map[string]string{"campaign-id": "4", "reason": "abort window"},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/rollback",
			wantBody: map[string]any{"campaign_id": float64(4), "reason": "abort window"},
		},
		{
			name:     "runs",
			verb:     "+runs",
			set:      map[string]string{"campaign-id": "4", "repo-id": "8"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration/runs",
			wantQuery: map[string]string{"campaign_id": "4", "repo_id": "8"},
		},
		{
			name:     "runs without repo",
			verb:     "+runs",
			set:      map[string]string{"campaign-id": "4"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration/runs",
			wantQuery: map[string]string{"campaign_id": "4"},
		},
		{
			name:     "parity",
			verb:     "+parity",
			set:      map[string]string{"repo-id": "8"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration/parity",
			wantQuery: map[string]string{"repo_id": "8"},
		},
		{
			name:     "waivers",
			verb:     "+waivers",
			set:      map[string]string{"repo-id": "8"},
			wantMeth: http.MethodGet, wantPath: "/api/v1/migration/waivers",
			wantQuery: map[string]string{"repo_id": "8"},
		},
		{
			name: "waiver-add",
			verb: "+waiver-add",
			set: map[string]string{
				"repo-id": "8", "category": "unsupported",
				"key": "release_assets/v2.0.0", "reason": "assets not replicated",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/waiver",
			wantBody: map[string]any{
				"repo_id":  float64(8),
				"category": "unsupported",
				"key":      "release_assets/v2.0.0",
				"reason":   "assets not replicated",
			},
		},
		{
			name: "waiver-delete",
			verb: "+waiver-delete",
			set: map[string]string{
				"repo-id": "8", "category": "member", "key": "alice",
			},
			wantMeth: http.MethodPost, wantPath: "/api/v1/migration/waiver/delete",
			wantBody: map[string]any{
				"repo_id":  float64(8),
				"category": "member",
				"key":      "alice",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, got := newMigrationServer(t)
			c := client.New(srv.URL, "test-key")
			cmd := migrationSubCmd(t, tc.verb)
			for k, v := range tc.set {
				require.NoError(t, cmd.Flags().Set(k, v))
			}
			env, err := migrationHandlers[tc.verb](c, &config.Config{}, cmd, nil)
			require.NoError(t, err)
			require.NotNil(t, env)
			require.True(t, env.OK, "success envelope expected: %+v", env)

			assert.Equal(t, 1, got.hits)
			assert.Equal(t, tc.wantMeth, got.method)
			assert.Equal(t, tc.wantPath, got.path)
			if tc.wantQuery != nil {
				for k, want := range tc.wantQuery {
					assert.Equal(t, want, got.query.Get(k), "query %s", k)
				}
				assert.Equal(t, len(tc.wantQuery), len(got.query), "unexpected query params: %v", got.query)
			}
			if tc.wantBody != nil {
				assert.Equal(t, tc.wantBody, got.body)
			}
		})
	}
}

// TestMigrationMissingFlagsLocalError 缺参/非法 ID 必须在本地报错,不发 HTTP 请求。
func TestMigrationMissingFlagsLocalError(t *testing.T) {
	oldYes := cmdutil.Yes
	cmdutil.Yes = true
	defer func() { cmdutil.Yes = oldYes }()

	cases := []struct {
		name    string
		verb    string
		set     map[string]string
		wantErr string
	}{
		{"get no id", "+get", nil, "--id"},
		{"get non-numeric id", "+get", map[string]string{"id": "abc"}, "正整数"},
		{"get zero id", "+get", map[string]string{"id": "0"}, "正整数"},
		{"list bad project id", "+list", map[string]string{"project-id": "x"}, "正整数"},
		{"create no name", "+create", nil, "--name"},
		{"create no source platform", "+create", map[string]string{"name": "c"}, "--source-platform-id"},
		{"create no target platform", "+create", map[string]string{"name": "c", "source-platform-id": "1"}, "--target-platform-id"},
		{"create same platforms", "+create", map[string]string{"name": "c", "source-platform-id": "1", "target-platform-id": "1"}, "不能相同"},
		{"create no callback url", "+create", map[string]string{"name": "c", "source-platform-id": "1", "target-platform-id": "2"}, "--callback-url"},
		{"create bad project id", "+create", map[string]string{
			"name": "c", "source-platform-id": "1", "target-platform-id": "2",
			"callback-url": "https://example.com/cb", "project-id": "0",
		}, "正整数"},
		{"add-repo no campaign", "+add-repo", nil, "--campaign-id"},
		{"add-repo no source repo", "+add-repo", map[string]string{"campaign-id": "4"}, "--source-repo-key"},
		{"add-repo no owner", "+add-repo", map[string]string{"campaign-id": "4", "source-repo-key": "s"}, "--target-owner"},
		{"add-repo no name", "+add-repo", map[string]string{"campaign-id": "4", "source-repo-key": "s", "target-owner": "o"}, "--target-name"},
		{"repos no campaign", "+repos", nil, "--campaign-id"},
		{"prepare no campaign", "+prepare", nil, "--campaign-id"},
		{"verify no campaign", "+verify", nil, "--campaign-id"},
		{"cutover no campaign", "+cutover", nil, "--campaign-id"},
		{"rollback no campaign", "+rollback", map[string]string{"reason": "x"}, "--campaign-id"},
		{"rollback no reason", "+rollback", map[string]string{"campaign-id": "4"}, "--reason"},
		{"runs no campaign", "+runs", nil, "--campaign-id"},
		{"runs bad repo", "+runs", map[string]string{"campaign-id": "4", "repo-id": "x"}, "正整数"},
		{"parity no repo", "+parity", nil, "--repo-id"},
		{"waivers no repo", "+waivers", nil, "--repo-id"},
		{"waiver-add no repo", "+waiver-add", nil, "--repo-id"},
		{"waiver-add no category", "+waiver-add", map[string]string{"repo-id": "8"}, "--category"},
		{"waiver-add no key", "+waiver-add", map[string]string{"repo-id": "8", "category": "member"}, "--key"},
		{"waiver-add no reason", "+waiver-add", map[string]string{"repo-id": "8", "category": "member", "key": "alice"}, "--reason"},
		{"waiver-delete no repo", "+waiver-delete", nil, "--repo-id"},
		{"waiver-delete no category", "+waiver-delete", map[string]string{"repo-id": "8"}, "--category"},
		{"waiver-delete no key", "+waiver-delete", map[string]string{"repo-id": "8", "category": "member"}, "--key"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, got := newMigrationServer(t)
			c := client.New(srv.URL, "test-key")
			cmd := migrationSubCmd(t, tc.verb)
			for k, v := range tc.set {
				require.NoError(t, cmd.Flags().Set(k, v))
			}
			_, err := migrationHandlers[tc.verb](c, &config.Config{}, cmd, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.Equal(t, 0, got.hits, "本地校验失败不应发起 HTTP 请求")
		})
	}
}

// TestMigrationRejectsFlagsOfOtherCommands 未允许的 flag 显式设置时必须报错(不静默丢弃)。
func TestMigrationRejectsFlagsOfOtherCommands(t *testing.T) {
	cases := []struct {
		verb string
		flag string
	}{
		{"+list", "id"},
		{"+get", "campaign-id"},
		{"+create", "reason"},
		{"+add-repo", "id"},
		{"+repos", "id"},
		{"+prepare", "id"},
		{"+verify", "reason"},
		{"+cutover", "reason"},
		{"+rollback", "id"},
		{"+runs", "id"},
		{"+parity", "campaign-id"},
		{"+waivers", "campaign-id"},
		{"+waiver-add", "campaign-id"},
		{"+waiver-delete", "reason"},
	}
	for _, tc := range cases {
		t.Run(tc.verb+" --"+tc.flag, func(t *testing.T) {
			cmd := migrationSubCmd(t, tc.verb)
			require.NoError(t, cmd.Flags().Set(tc.flag, "1"))
			err := cmd.PreRunE(cmd, nil)
			require.Error(t, err, "%s 不该接受 --%s", tc.verb, tc.flag)
			assert.Contains(t, err.Error(), "--"+tc.flag)
		})
	}
}

// TestMigrationAcceptsItsOwnFlags 反向:各命令允许的 flag 不能被误拒。
func TestMigrationAcceptsItsOwnFlags(t *testing.T) {
	cases := []struct {
		verb string
		flag string
	}{
		{"+list", "project-id"},
		{"+get", "id"},
		{"+create", "project-id"},
		{"+create", "name"},
		{"+create", "description"},
		{"+create", "source-platform-id"},
		{"+create", "target-platform-id"},
		{"+create", "callback-url"},
		{"+create", "metadata-types"},
		{"+create", "seed-strategy"},
		{"+add-repo", "campaign-id"},
		{"+add-repo", "source-repo-key"},
		{"+add-repo", "target-owner"},
		{"+add-repo", "target-name"},
		{"+repos", "campaign-id"},
		{"+prepare", "campaign-id"},
		{"+verify", "campaign-id"},
		{"+cutover", "campaign-id"},
		{"+rollback", "campaign-id"},
		{"+rollback", "reason"},
		{"+runs", "campaign-id"},
		{"+runs", "repo-id"},
		{"+parity", "repo-id"},
		{"+waivers", "repo-id"},
		{"+waiver-add", "repo-id"},
		{"+waiver-add", "category"},
		{"+waiver-add", "key"},
		{"+waiver-add", "reason"},
		{"+waiver-delete", "repo-id"},
		{"+waiver-delete", "category"},
		{"+waiver-delete", "key"},
	}
	for _, tc := range cases {
		t.Run(tc.verb+" --"+tc.flag, func(t *testing.T) {
			cmd := migrationSubCmd(t, tc.verb)
			require.NoError(t, cmd.Flags().Set(tc.flag, "1"))
			require.NoError(t, cmd.PreRunE(cmd, nil), "%s 应当接受 --%s", tc.verb, tc.flag)
		})
	}
}

// TestMigrationWriteCommandsConfirm 写/危险操作未确认时应返回 409 且不发请求。
func TestMigrationWriteCommandsConfirm(t *testing.T) {
	oldYes := cmdutil.Yes
	cmdutil.Yes = false
	defer func() { cmdutil.Yes = oldYes }()

	cases := []struct {
		verb string
		set  map[string]string
	}{
		{"+create", map[string]string{
			"name": "c", "source-platform-id": "1", "target-platform-id": "2",
			"callback-url": "https://example.com/cb",
		}},
		{"+add-repo", map[string]string{
			"campaign-id": "4", "source-repo-key": "s", "target-owner": "o", "target-name": "n",
		}},
		{"+prepare", map[string]string{"campaign-id": "4"}},
		{"+verify", map[string]string{"campaign-id": "4"}},
		{"+cutover", map[string]string{"campaign-id": "4"}},
		{"+rollback", map[string]string{"campaign-id": "4", "reason": "abort"}},
		{"+waiver-add", map[string]string{
			"repo-id": "8", "category": "member", "key": "alice", "reason": "ok",
		}},
		{"+waiver-delete", map[string]string{
			"repo-id": "8", "category": "member", "key": "alice",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.verb, func(t *testing.T) {
			srv, got := newMigrationServer(t)
			c := client.New(srv.URL, "test-key")
			cmd := migrationSubCmd(t, tc.verb)
			for k, v := range tc.set {
				require.NoError(t, cmd.Flags().Set(k, v))
			}
			env, err := migrationHandlers[tc.verb](c, &config.Config{}, cmd, nil)
			require.NoError(t, err)
			require.NotNil(t, env, "%s 未确认时应当返回拒绝信封", tc.verb)
			require.False(t, env.OK, "%s 未确认时不该执行", tc.verb)
			require.NotNil(t, env.Error)
			assert.Equal(t, 409, env.Error.Code)
			assert.Equal(t, 0, got.hits, "未确认时不应发起 HTTP 请求")
		})
	}
}

// TestMigrationReadOpsNeedNoConfirm 只读操作不需要 --yes。
func TestMigrationReadOpsNeedNoConfirm(t *testing.T) {
	oldYes := cmdutil.Yes
	cmdutil.Yes = false
	defer func() { cmdutil.Yes = oldYes }()

	cases := []struct {
		verb string
		set  map[string]string
	}{
		{"+list", nil},
		{"+get", map[string]string{"id": "9"}},
		{"+repos", map[string]string{"campaign-id": "4"}},
		{"+runs", map[string]string{"campaign-id": "4"}},
		{"+parity", map[string]string{"repo-id": "8"}},
		{"+waivers", map[string]string{"repo-id": "8"}},
	}
	for _, tc := range cases {
		t.Run(tc.verb, func(t *testing.T) {
			srv, got := newMigrationServer(t)
			c := client.New(srv.URL, "test-key")
			cmd := migrationSubCmd(t, tc.verb)
			for k, v := range tc.set {
				require.NoError(t, cmd.Flags().Set(k, v))
			}
			env, err := migrationHandlers[tc.verb](c, &config.Config{}, cmd, nil)
			require.NoError(t, err)
			require.NotNil(t, env)
			assert.True(t, env.OK)
			assert.Equal(t, 1, got.hits)
		})
	}
}

// TestMigrationCreateValidatesProjectBeforeConfirm --project-id 校验必须先于确认闸门:
// 非法 project-id 即使未加 --yes 也应直接报参数错误,而不是先弹确认。
func TestMigrationCreateValidatesProjectBeforeConfirm(t *testing.T) {
	oldYes := cmdutil.Yes
	cmdutil.Yes = false
	defer func() { cmdutil.Yes = oldYes }()

	srv, got := newMigrationServer(t)
	c := client.New(srv.URL, "test-key")
	cmd := migrationSubCmd(t, "+create")
	for k, v := range map[string]string{
		"name": "c", "source-platform-id": "1", "target-platform-id": "2",
		"callback-url": "https://example.com/cb", "project-id": "bad",
	} {
		require.NoError(t, cmd.Flags().Set(k, v))
	}
	env, err := migrationCreate(c, &config.Config{}, cmd, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--project-id")
	assert.Nil(t, env, "参数校验失败不应返回确认信封")
	assert.Equal(t, 0, got.hits)
}
