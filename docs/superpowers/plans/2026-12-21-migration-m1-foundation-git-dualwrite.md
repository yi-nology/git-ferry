# 仓库搬迁双写 M1（基座与 Git 双写）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地设计 §16 的 M1：搬迁活动数据模型、阶段状态机、活动/仓库对 CRUD、prepare（预检 + 建目标仓 + Git 种子 + webhook/规则接线）、Git refs Parity、cutover（归档冻结/最终追平/门禁/启用/回滚）与壳层 API，使单仓 GitLab→GitLab 跨实例 Git 双写闭环可演示。

**Architecture:** 在 `git-ferry-core` 新增 `migration` 纯逻辑包（状态机/refs Parity/报告）与 `service` 编排层（`service/migration_*.go`），复用现有 `SyncTask`/`WebhookRule`/执行器/仓储模式；壳层走 custom router（同 projects 模式）+ `idl/migration.thrift` 供 apidoc 生成 OpenAPI。GitLab 项目归档能力缺失于 SDK，先在 `go-git-platform` 增加 `ArchiveManager`。

**Tech Stack:** Go 1.27.x（Hertz + GORM + SQLite/MySQL）、`go-git-platform` SDK、`oekit/pkg/errors`、`oekit/logx`、Hertz custom router、`cmd/apidoc`、Vue 前端本次不涉及。

**Spec:** `docs/design/migration-dual-write-design.md`

## Global Constraints

- **依赖顺序**：SDK 归档能力先发布（或联调用本地 `go.work`），core 升 `go-git-platform` 版本后再升壳层；所有 `go.mod` 最终必须指真实发布的 tag，不用 `replace`。
- **不修改已发布迁移**：`model/migrate.go` 只追加 `Version: 25`；新模型同时登记 `allModels` 与迁移，二者缺一不可。
- **错误处理**：包装用 `github.com/oekit/pkg/errors` 的 `errors.Wrap`；禁止 stdlib `errors` 导入、禁止 `fmt.Errorf(...%w...)`；纯格式化报错可用 `fmt.Errorf`。
- **日志与并发**：日志用 `logx.Delegating("组件名")` kv 风格，不直连 `slog.*`；禁止裸 `go func()`，统一 `oekit/concurrency/async`。
- **M1 范围边界**：只实现 Git 双写；`policy.metadata_types` 非空时 `PrepareMigration` 必须返回 `ErrMigrationMetadataUnsupported`（M2 才启用元数据，M1 不得用于生产切换）。成员只读/角色恢复、Wiki/LFS 检测、元数据事件/回扫、前端页面在 M2/M3。
- **阶段推进**：所有阶段转换必须过 `migration.CanTransition`，非法转换返回错误；cutover 的最终门禁必须在源仓冻结后重新跑，不复用 verifying 的旧报告。
- **测试命令**：core `cd git-ferry-core && go test ./... -race -count=1`；壳层 `cd git-ferry && go test ./... -race -count=1`（至少跑相关包 + `internal/pkg/swagger`）；SDK `cd go-git-platform && go test ./provider/... ./adapter/gitlab/...`。
- **提交纪律**：不 `git add -A`（工作树可能有大二进制或他人改动）；壳层提交只用 `scripts/release-commit.sh <msg-file> <paths...>`；其他两仓按各自惯例只提交任务相关路径；**未经用户明确指示不 push/tag**。
- **实证优先**：每个 Task 先写失败测试，跑出预期 FAIL，再实现到 PASS；不跳步。

---

## File Structure

**go-git-platform（`/Users/zhangyi/my_project/go-git-platform`）**

| 文件 | 职责 |
|---|---|
| `provider/iface_archive.go` | 新增 `ArchiveManager` 可选能力接口（Archive/Unarchive） |
| `provider/provider.go` | `CapabilitySet` 增加 `Archive bool` |
| `provider/capabilities.go` | `DeriveCapabilities` 识别 `ArchiveManager` |
| `adapter/gitlab/archive.go` | GitLab 实现（`Projects.ArchiveProject`/`UnarchiveProject`） |
| `adapter/gitlab/archive_test.go` | wire 路径与错误断言测试 |

**git-ferry-core（`/Users/zhangyi/my_project/gitlib-hub/git-ferry-core`）**

| 文件 | 职责 |
|---|---|
| `model/migration.go` | 迁移活动/仓库对/运行/事件作业模型、阶段常量、策略 JSON、请求结构 |
| `model/migration_mapping.go` | `MigrationMapping` 新增 `CampaignID` 字段 |
| `model/constants.go` | 四张新表表名 |
| `model/init.go` | `allModels` 登记四个新模型 |
| `model/migrate.go` | v25 迁移（建表 + `migration_mappings` 扩列/加宽） |
| `model/migrate_v25_test.go` | 新表/新列存在性 + 重复 Apply 幂等 |
| `model/migration_test.go` | 策略默认值与解析测试 |
| `repository/migration_repository.go` | Campaign/Repo/Run 仓储 |
| `repository/migration_repository_test.go` | CRUD/列表/唯一约束测试 |
| `repository/migration_mapping_repository.go` | `Save` 回填 `campaign_id`；加 `ListByCampaign` |
| `migration/state.go` | 阶段转换表与 `CanTransition` |
| `migration/state_test.go` | 转换矩阵测试 |
| `migration/parity.go` | `Check`/`ParityReport`/`RefSnapshot`/`CompareRefs`/`MergeParityReports` |
| `migration/parity_test.go` | refs 对比与报告合并测试 |
| `migration/report.go` | `PrepareReport`/`CutoverReport` 类型 |
| `service/migration_service.go` | Service 字段接入 + 活动/仓库对 CRUD + 阶段辅助 + 运行记录 |
| `service/migration_platform.go` | `migrationPlatform` 接口 + SDK 实现（含 `CollectRefs`）、`migrationGitSyncer` 实现 |
| `service/migration_prepare.go` | `PrepareMigration`：预检、建目标仓、托管任务、webhook/规则接线、种子运行 |
| `service/migration_verify.go` | `VerifyMigration`、`CutoverMigration`、`RollbackMigration` |
| `service/migration_test_helpers_test.go` | fake platform/git syncer + 测试服务夹具 |
| `service/migration_service_test.go` | CRUD、prepare、verify/cutover/rollback 测试 |
| `service/bootstrap.go` / `service/service.go` | 新仓储与默认平台/同步器接线 |

**git-ferry（`/Users/zhangyi/my_project/gitlib-hub/git-ferry`）**

| 文件 | 职责 |
|---|---|
| `idl/migration.thrift` | 迁移域 DTO + 路由契约 |
| `biz/handler/git_sync/migration.go` | HTTP handlers（项目鉴权 + 审计 + 响应） |
| `biz/router/custom.go` | 注册 `/api/v1/migrations*` 与 `/api/v1/migration*` |
| `docs/openapi.json` / `internal/pkg/swagger/openapi.json` | `make apidoc` 生成物 |

---

### Task 1: go-git-platform 增加 GitLab 仓库归档能力

**Files:**
- Create: `provider/iface_archive.go`
- Modify: `provider/provider.go`（CapabilitySet 字段）
- Modify: `provider/capabilities.go`（DeriveCapabilities）
- Create: `adapter/gitlab/archive.go`
- Test: `adapter/gitlab/archive_test.go`

**Interfaces:**
- Produces: `provider.ArchiveManager`：`ArchiveRepo(ctx, owner, repo string) error`、`UnarchiveRepo(ctx, owner, repo string) error`；`provider.CapabilitySet.Archive bool`。后续 core Task 6/7 依赖这个能力做冻结/回滚。

- [ ] **Step 1: 写失败测试** — `adapter/gitlab/archive_test.go`

```go
package gitlab_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yi-nology/go-git-platform/model"
	"github.com/yi-nology/go-git-platform/provider"
)

func TestArchiveAndUnarchiveRepo(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		writeJSON(w, map[string]any{"id": 1, "path_with_namespace": "owner/repo"})
	}))
	defer srv.Close()

	p := newTestProvider(t, srv)
	am, ok := p.(provider.ArchiveManager)
	if !ok {
		t.Fatal("gitlab provider must implement provider.ArchiveManager")
	}
	if err := am.ArchiveRepo(context.Background(), "owner", "repo"); err != nil {
		t.Fatalf("ArchiveRepo: %v", err)
	}
	if err := am.UnarchiveRepo(context.Background(), "owner", "repo"); err != nil {
		t.Fatalf("UnarchiveRepo: %v", err)
	}
	want := []string{
		"POST /api/v4/projects/owner/repo/archive",
		"POST /api/v4/projects/owner/repo/unarchive",
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("call[%d] = %q, want %q", i, calls[i], want[i])
		}
	}
	if !p.Capabilities().Archive {
		t.Error("Capabilities().Archive must be true for gitlab provider")
	}
}

func TestArchiveRepo_WrapsPlatformError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, map[string]any{"message": "403 Forbidden"})
	}))
	defer srv.Close()
	p := newTestProvider(t, srv)
	am := p.(provider.ArchiveManager)
	err := am.ArchiveRepo(context.Background(), "owner", "repo")
	if err == nil {
		t.Fatal("expected error for 403")
	}
	pe, ok := err.(*provider.ProviderError)
	if !ok || pe.Platform != model.PlatformGitLab {
		t.Fatalf("error = %T %v, want *provider.ProviderError with gitlab platform", err, err)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/go-git-platform && go test ./provider/... ./adapter/gitlab/... -run 'TestArchive' -count=1`
Expected: FAIL（`provider.ArchiveManager` / `Capabilities().Archive` 未定义）

- [ ] **Step 3: 新增接口并接线 capability**

`provider/iface_archive.go`：

```go
package provider

import "context"

// ArchiveManager archives a repository (making it read-only on platforms
// that support project archiving, e.g. GitLab) and can reverse it.
//
// Optional capability: gate on Provider.Capabilities().Archive or a type
// assertion before use, same convention as the other optional interfaces.
type ArchiveManager interface {
	ArchiveRepo(ctx context.Context, owner, repo string) error
	UnarchiveRepo(ctx context.Context, owner, repo string) error
}
```

`provider/provider.go` 的 `CapabilitySet` 增加一行：`Archive bool // provider.ArchiveManager`。
`provider/capabilities.go` 的 `DeriveCapabilities` 增加：

```go
	_, archive := p.(ArchiveManager)
```

并在返回的 `CapabilitySet` 字面量中增加 `Archive: archive,`。

- [ ] **Step 4: 实现 GitLab 适配器**

`adapter/gitlab/archive.go`：

```go
package gitlab

import (
	"context"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/yi-nology/go-git-platform/model"
	"github.com/yi-nology/go-git-platform/provider"
)

// ArchiveRepo implements provider.ArchiveManager.
func (p *Provider) ArchiveRepo(ctx context.Context, owner, repo string) error {
	if _, _, err := p.client.Projects.ArchiveProject(pidOf(owner, repo), gitlab.WithContext(ctx)); err != nil {
		return provider.Wrap(model.PlatformGitLab, "ArchiveRepo", err)
	}
	return nil
}

// UnarchiveRepo implements provider.ArchiveManager.
func (p *Provider) UnarchiveRepo(ctx context.Context, owner, repo string) error {
	if _, _, err := p.client.Projects.UnarchiveProject(pidOf(owner, repo), gitlab.WithContext(ctx)); err != nil {
		return provider.Wrap(model.PlatformGitLab, "UnarchiveRepo", err)
	}
	return nil
}

var _ provider.ArchiveManager = (*Provider)(nil)
```

- [ ] **Step 5: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/go-git-platform && go test ./provider/... ./adapter/gitlab/... -run 'TestArchive' -count=1`
Expected: PASS
再跑: `go test ./provider/... ./adapter/gitlab/... -count=1`
Expected: PASS（若合同测试要求，按失败信息补 GitLab 的 CapabilitySet 声明；不要改其他平台）

- [ ] **Step 6: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/go-git-platform
git add provider/iface_archive.go provider/provider.go provider/capabilities.go adapter/gitlab/archive.go adapter/gitlab/archive_test.go
git commit -m "feat(gitlab): ArchiveManager archive/unarchive project"
```
发版步骤（需用户确认后执行）：`CHANGELOG.md` 顶部加 `## [v1.17.0] - 2026-12-21` 段（Added：GitLab 项目归档能力），提交 `chore(release): v1.17.0` 并打 tag `v1.17.0`。

---

### Task 2: core 搬迁模型与 schema v25

**Files:**
- Create: `model/migration.go`
- Modify: `model/migration_mapping.go`, `model/constants.go`, `model/init.go`, `model/migrate.go`
- Test: `model/migrate_v25_test.go`, `model/migration_test.go`

**Interfaces:**
- Produces: `model.MigrationCampaign`、`model.MigrationRepo`、`model.MigrationRun`、`model.MigrationEventJob`、`model.MigrationPolicy`、`DefaultMigrationPolicy()`、`ParseMigrationPolicy(raw string) (MigrationPolicy, error)`、`(MigrationPolicy).Marshal() (string, error)`、阶段常量 `MigrationPhase*`、仓库状态 `MigrationRepoStatePending`、运行常量 `MigrationRunKind*/MigrationRunStatus*`、请求类型 `CreateMigrationCampaignRequest`/`UpdateMigrationCampaignRequest`/`AddMigrationRepoRequest`、表名 `TableMigrationCampaigns/TableMigrationRepos/TableMigrationRuns/TableMigrationEventJobs`。

- [ ] **Step 1: 写失败测试** — `model/migrate_v25_test.go`

```go
package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMigrationV25CreatesTablesAndColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&MigrationMapping{}))

	var v25 *Migration
	for i := range migrations {
		if migrations[i].Version == 25 {
			v25 = &migrations[i]
			break
		}
	}
	require.NotNil(t, v25, "v25 migration must exist")
	require.NoError(t, v25.Apply(db))

	for _, m := range []any{
		&MigrationCampaign{}, &MigrationRepo{}, &MigrationRun{}, &MigrationEventJob{}, &MigrationMapping{},
	} {
		require.True(t, db.Migrator().HasTable(m), "table missing for %T", m)
	}
	require.True(t, db.Migrator().HasColumn(&MigrationMapping{}, "campaign_id"))

	// 迁移可重复执行(幂等),不因已存在表/列失败。
	require.NoError(t, v25.Apply(db))
}
```

`model/migration_test.go`：

```go
package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMigrationPolicyDefaultsAndParse(t *testing.T) {
	p, err := ParseMigrationPolicy("")
	require.NoError(t, err)
	require.Equal(t, "api_replay", p.SeedStrategy)
	require.True(t, p.PropagateDeletes)
	require.Equal(t, 300, p.SweepIntervalSec)
	require.Equal(t, "allow", p.ForcePushPolicy)

	raw, err := p.Marshal()
	require.NoError(t, err)
	got, err := ParseMigrationPolicy(raw)
	require.NoError(t, err)
	require.Equal(t, p, got)

	_, err = ParseMigrationPolicy("{not-json")
	require.Error(t, err)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./model -run 'TestMigrationV25|TestMigrationPolicyDefaults' -count=1`
Expected: FAIL（`MigrationCampaign` 等未定义）

- [ ] **Step 3: 新增模型文件**

`model/migration.go`：

```go
package model

import (
	"encoding/json"
	"time"

	"github.com/oekit/pkg/errors"
	"gorm.io/gorm"
)

// 搬迁活动阶段(设计 §6.1)。
const (
	MigrationPhasePrepare    = "prepare"
	MigrationPhaseDualWrite  = "dual_write"
	MigrationPhaseVerifying  = "verifying"
	MigrationPhaseCutover    = "cutover"
	MigrationPhaseCompleted  = "completed"
	MigrationPhaseRolledBack = "rolled_back"
	MigrationPhaseFailed     = "failed"
)

// MigrationRepoStatePending 仓库对尚未 prepare 的状态(阶段值复用 MigrationPhase*)。
const MigrationRepoStatePending = "pending"

// MigrationRun.Kind / Status。
const (
	MigrationRunKindPreflight = "preflight"
	MigrationRunKindSeedGit   = "seed_git"
	MigrationRunKindVerify    = "verify"
	MigrationRunKindCutover   = "cutover"
	MigrationRunKindRollback  = "rollback"
	MigrationRunKindCleanup   = "cleanup"

	MigrationRunStatusRunning = "running"
	MigrationRunStatusSuccess = "success"
	MigrationRunStatusFailed  = "failed"
)

// MigrationPolicy 活动策略(JSON 存 migration_campaigns.policy)。
type MigrationPolicy struct {
	MetadataTypes    []string          `json:"metadata_types,omitempty"`
	SeedStrategy     string            `json:"seed_strategy,omitempty"`
	PropagateDeletes bool              `json:"propagate_deletes"`
	SweepIntervalSec int               `json:"sweep_interval_sec"`
	ForcePushPolicy  string            `json:"force_push_policy"`
	AllowWaivers     bool              `json:"allow_waivers"`
	MemberMap        map[string]string `json:"member_map,omitempty"`
	CallbackURL      string            `json:"callback_url"`
}

// DefaultMigrationPolicy 返回默认策略(M1 只支持 api_replay 种子)。
func DefaultMigrationPolicy() MigrationPolicy {
	return MigrationPolicy{
		SeedStrategy:     "api_replay",
		PropagateDeletes: true,
		SweepIntervalSec: 300,
		ForcePushPolicy:  "allow",
		AllowWaivers:     true,
	}
}

// ParseMigrationPolicy 解析 Policy JSON;空串返回默认值。
func ParseMigrationPolicy(raw string) (MigrationPolicy, error) {
	p := DefaultMigrationPolicy()
	if raw == "" {
		return p, nil
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return MigrationPolicy{}, errors.Wrap(err, "parse migration policy")
	}
	return p, nil
}

// Marshal 序列化策略。
func (p MigrationPolicy) Marshal() (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", errors.Wrap(err, "marshal migration policy")
	}
	return string(b), nil
}

// MigrationCampaign 搬迁活动:源/目标平台 + 阶段 + 策略。
type MigrationCampaign struct {
	ID               uint           `json:"id" gorm:"primaryKey"`
	ProjectID        uint           `json:"project_id" gorm:"not null;default:0;index"`
	Key              string         `json:"key" gorm:"uniqueIndex;size:128;not null"`
	Name             string         `json:"name" gorm:"size:200;not null"`
	Description      string         `json:"description" gorm:"type:text"`
	SourcePlatformID uint           `json:"source_platform_id" gorm:"not null;index"`
	TargetPlatformID uint           `json:"target_platform_id" gorm:"not null;index"`
	Phase            string         `json:"phase" gorm:"size:20;not null;default:'prepare';index"`
	Policy           string         `json:"policy" gorm:"type:text"`
	CreatedBy        string         `json:"created_by" gorm:"size:128"`
	StartedAt        *time.Time     `json:"started_at"`
	CompletedAt      *time.Time     `json:"completed_at"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `json:"-" gorm:"index"`
}

func (MigrationCampaign) TableName() string { return TableMigrationCampaigns }

// MigrationRepo 活动内的一个仓库对(源 → 目标)。
type MigrationRepo struct {
	ID                uint       `json:"id" gorm:"primaryKey"`
	CampaignID        uint       `json:"campaign_id" gorm:"not null;uniqueIndex:uk_migration_repos_source,priority:1;index"`
	SourceRepoKey     string     `json:"source_repo_key" gorm:"size:255;not null;uniqueIndex:uk_migration_repos_source,priority:2"`
	TargetRepoKey     string     `json:"target_repo_key" gorm:"size:255;index"`
	TargetOwner       string     `json:"target_owner" gorm:"size:200;not null"`
	TargetName        string     `json:"target_name" gorm:"size:200;not null"`
	State             string     `json:"state" gorm:"size:20;not null;default:'pending';index"`
	SyncTaskKey       string     `json:"sync_task_key" gorm:"size:64"`
	WikiSyncTaskKey   string     `json:"wiki_sync_task_key" gorm:"size:64"`
	SourceWebhookID   int64      `json:"source_webhook_id"`
	SeedStrategyUsed  string     `json:"seed_strategy_used" gorm:"size:32"`
	MetadataWatermark string     `json:"metadata_watermark" gorm:"type:text"`
	Parity            string     `json:"parity" gorm:"type:text"`
	ParityCheckedAt   *time.Time `json:"parity_checked_at"`
	TargetWritable    bool       `json:"target_writable" gorm:"not null;default:false"`
	SourceFrozenAt    *time.Time `json:"source_frozen_at"`
	LastError         string     `json:"last_error" gorm:"type:text"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

func (MigrationRepo) TableName() string { return TableMigrationRepos }

// MigrationRun 活动级/仓库级动作记录。
type MigrationRun struct {
	ID         uint       `json:"id" gorm:"primaryKey"`
	CampaignID uint       `json:"campaign_id" gorm:"not null;index"`
	RepoID     uint       `json:"repo_id" gorm:"not null;default:0;index"`
	Kind       string     `json:"kind" gorm:"size:32;not null"`
	Trigger    string     `json:"trigger" gorm:"size:32"`
	Status     string     `json:"status" gorm:"size:20;not null;index"`
	Summary    string     `json:"summary" gorm:"type:text"`
	Error      string     `json:"error" gorm:"type:text"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	DurationMs int64      `json:"duration_ms"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (MigrationRun) TableName() string { return TableMigrationRuns }

// MigrationEventJob 元数据增量持久作业(M1 建表,worker 在 M2 启用)。
type MigrationEventJob struct {
	ID            uint       `json:"id" gorm:"primaryKey"`
	CampaignID    uint       `json:"campaign_id" gorm:"not null;index"`
	RepoID        uint       `json:"repo_id" gorm:"not null;index;uniqueIndex:uk_migration_event_jobs_event,priority:1"`
	EventID       *uint      `json:"event_id" gorm:"uniqueIndex:uk_migration_event_jobs_event,priority:2"`
	Kind          string     `json:"kind" gorm:"size:20;not null"`
	ObjectType    string     `json:"object_type" gorm:"size:32;not null"`
	SourceKey     string     `json:"source_key" gorm:"size:255;not null"`
	Status        string     `json:"status" gorm:"size:20;not null;default:'pending';index"`
	Attempt       int        `json:"attempt" gorm:"not null;default:0"`
	NextAttemptAt *time.Time `json:"next_attempt_at"`
	LeaseUntil    *time.Time `json:"lease_until"`
	Owner         string     `json:"owner" gorm:"size:128"`
	LastError     string     `json:"last_error" gorm:"type:text"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (MigrationEventJob) TableName() string { return TableMigrationEventJobs }

// CreateMigrationCampaignRequest 创建搬迁活动请求。
type CreateMigrationCampaignRequest struct {
	ProjectID        uint     `json:"project_id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	SourcePlatformID uint     `json:"source_platform_id"`
	TargetPlatformID uint     `json:"target_platform_id"`
	MetadataTypes    []string `json:"metadata_types"`
	SeedStrategy     string   `json:"seed_strategy"`
	CallbackURL      string   `json:"callback_url"`
}

// UpdateMigrationCampaignRequest 更新活动(仅展示字段;策略进入 dual_write 后冻结)。
type UpdateMigrationCampaignRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// AddMigrationRepoRequest 添加仓库对(prepare 阶段)。
type AddMigrationRepoRequest struct {
	SourceRepoKey string `json:"source_repo_key"`
	TargetOwner   string `json:"target_owner"`
	TargetName    string `json:"target_name"`
}
```

- [ ] **Step 3.5: `MigrationMapping` 增加活动归属字段** — `model/migration_mapping.go`

在 `MigrationMapping` 结构体 `ID` 字段后增加：

```go
	// CampaignID 所属搬迁活动(M2 回扫/门禁按活动取映射;旧一次性迁移行为 0)。
	CampaignID uint `json:"campaignId" gorm:"not null;default:0;index"`
```

- [ ] **Step 4: 登记表名、模型与 v25 迁移**

`model/constants.go` 末（其余表名旁）增加：

```go
	TableMigrationCampaigns = "migration_campaigns"
	TableMigrationRepos     = "migration_repos"
	TableMigrationRuns      = "migration_runs"
	TableMigrationEventJobs = "migration_event_jobs"
```

`model/init.go` 的 `allModels` 追加：`&MigrationCampaign{}, &MigrationRepo{}, &MigrationRun{}, &MigrationEventJob{},`。

`model/migrate.go` 的 `migrations` 列表末尾追加：

```go
	// v25 (2026-12-21): 仓库搬迁双写 —— 活动/仓库对/运行/元数据事件作业四表；
	// migration_mappings 增加 campaign_id 并扩宽 source_number/target_number(通用对象键)。
	{Version: 25, Name: "create migration campaigns/repos/runs/event_jobs and extend migration_mappings",
		Apply: func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(&MigrationCampaign{}, &MigrationRepo{}, &MigrationRun{}, &MigrationEventJob{}); err != nil {
				return err
			}
			if err := addTableColumnsIfMissing(tx, TableMigrationMappings, &MigrationMapping{}, map[string]string{
				"campaign_id": "integer NOT NULL DEFAULT 0",
			}); err != nil {
				return err
			}
			if !tx.Migrator().HasIndex(&MigrationMapping{}, "idx_migration_mappings_campaign") {
				if err := tx.Exec("CREATE INDEX idx_migration_mappings_campaign ON " +
					TableMigrationMappings + " (campaign_id)").Error; err != nil {
					return err
				}
			}
			return migrateV25WidenMappingKeys(tx)
		}},
```

并在同文件 `migrateV15WidenTaskKeys` 附近加入：

```go
// migrateV25WidenMappingKeys 把映射键列从 varchar(64) 扩到 varchar(255)
// (Release tag/Wiki slug/成员用户名等通用对象键)。sqlite 长度声明不约束,只处理 MySQL。
func migrateV25WidenMappingKeys(tx *gorm.DB) error {
	if tx.Name() != "mysql" {
		return nil
	}
	specs := []struct {
		table string
		col   string
		def   string
	}{
		{TableMigrationMappings, "source_number", "varchar(255) NOT NULL DEFAULT ''"},
		{TableMigrationMappings, "target_number", "varchar(255) NULL"},
	}
	for _, s := range specs {
		if err := tx.Exec("ALTER TABLE `" + s.table + "` MODIFY `" + s.col + "` " + s.def).Error; err != nil {
			return err
		}
	}
	return nil
}
```

- [ ] **Step 5: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./model -run 'TestMigrationV25|TestMigrationPolicyDefaults' -count=1`
Expected: PASS
再跑: `go test ./model -count=1`
Expected: PASS

- [ ] **Step 6: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add model/migration.go model/constants.go model/init.go model/migrate.go model/migrate_v25_test.go model/migration_test.go
git commit -m "feat: migration campaign models and schema v25"
```

---

### Task 3: core 搬迁仓储层与映射扩展

**Files:**
- Create: `repository/migration_repository.go`
- Test: `repository/migration_repository_test.go`
- Modify: `repository/migration_mapping_repository.go`
- Test: `repository/migration_mapping_repository_test.go`（追加断言）

**Interfaces:**
- Consumes: Task 2 的模型。
- Produces:
  - `repository.NewMigrationCampaignRepository(db) *MigrationCampaignRepository`：`Create(ctx, *model.MigrationCampaign) error`、`Get(ctx, uint) (*model.MigrationCampaign, error)`、`FindByKey(ctx, string) (*model.MigrationCampaign, error)`、`List(ctx, projectID uint, offset, limit int) ([]*model.MigrationCampaign, int64, error)`、`Update(ctx, *model.MigrationCampaign) error`、`UpdateFields(ctx, id uint, fields map[string]any) error`。
  - `repository.NewMigrationRepoRepository(db) *MigrationRepoRepository`：`Create`、`Get`、`ListByCampaign(ctx, campaignID uint) ([]*model.MigrationRepo, error)`、`FindByCampaignAndSource(ctx, campaignID uint, sourceRepoKey string) (*model.MigrationRepo, error)`、`UpdateFields(ctx, id uint, fields map[string]any) error`。
  - `repository.NewMigrationRunRepository(db) *MigrationRunRepository`：`Create`、`Update(ctx, *model.MigrationRun) error`、`ListByCampaign(ctx, campaignID, repoID uint, offset, limit int) ([]*model.MigrationRun, int64, error)`。
  - `MigrationMappingRepository.Save` 持久化 `campaign_id`；新增 `ListByCampaign(ctx, campaignID uint) ([]model.MigrationMapping, error)`。

- [ ] **Step 1: 写失败测试** — `repository/migration_repository_test.go`

```go
package repository

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/yi-nology/git-ferry-core/model"
)

func setupMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "mig.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.MigrationCampaign{}, &model.MigrationRepo{}, &model.MigrationRun{}, &model.MigrationMapping{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	return db
}

func TestMigrationCampaignRepositoryCRUD(t *testing.T) {
	db := setupMigrationDB(t)
	r := NewMigrationCampaignRepository(db)
	ctx := context.Background()
	c := &model.MigrationCampaign{ProjectID: 1, Key: "k1", Name: "m1", SourcePlatformID: 2, TargetPlatformID: 3, Phase: model.MigrationPhasePrepare}
	require.NoError(t, r.Create(ctx, c))

	got, err := r.Get(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, "k1", got.Key)

	require.NoError(t, r.UpdateFields(ctx, c.ID, map[string]any{"phase": model.MigrationPhaseDualWrite}))
	got, err = r.Get(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, model.MigrationPhaseDualWrite, got.Phase)

	list, total, err := r.List(ctx, 1, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, list, 1)
}

func TestMigrationRepoRepositoryUniqueSourcePerCampaign(t *testing.T) {
	db := setupMigrationDB(t)
	r := NewMigrationRepoRepository(db)
	ctx := context.Background()
	mr := &model.MigrationRepo{CampaignID: 1, SourceRepoKey: "src/app", TargetOwner: "dst", TargetName: "app", State: model.MigrationRepoStatePending}
	require.NoError(t, r.Create(ctx, mr))

	_, err := r.FindByCampaignAndSource(ctx, 1, "src/app")
	require.NoError(t, err)

	dup := &model.MigrationRepo{CampaignID: 1, SourceRepoKey: "src/app", TargetOwner: "dst", TargetName: "app"}
	require.Error(t, r.Create(ctx, dup), "duplicate source repo in campaign must be rejected")

	require.NoError(t, r.UpdateFields(ctx, mr.ID, map[string]any{"state": model.MigrationPhaseDualWrite}))
	list, err := r.ListByCampaign(ctx, 1)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, model.MigrationPhaseDualWrite, list[0].State)
}

func TestMigrationRunRepositoryList(t *testing.T) {
	db := setupMigrationDB(t)
	r := NewMigrationRunRepository(db)
	ctx := context.Background()
	run := &model.MigrationRun{CampaignID: 7, RepoID: 0, Kind: model.MigrationRunKindVerify, Status: model.MigrationRunStatusRunning}
	require.NoError(t, r.Create(ctx, run))
	run.Status = model.MigrationRunStatusSuccess
	require.NoError(t, r.Update(ctx, run))

	list, total, err := r.ListByCampaign(ctx, 7, 0, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, list, 1)
	require.Equal(t, model.MigrationRunStatusSuccess, list[0].Status)
}
```

在 `repository/migration_mapping_repository_test.go` 末尾追加：

```go
// TestMigrationMapping_CampaignIDPersists 活动归属必须随映射落库(M2 回扫按活动取映射)。
func TestMigrationMapping_CampaignIDPersists(t *testing.T) {
	d := setupMigrationMappingDB(t)
	m := &model.MigrationMapping{
		CampaignID: 9, SourcePlatform: "gitlab", SourceRepo: "src/app",
		ObjectType: model.MigrationObjectIssue, SourceNumber: "1", Status: model.MigrationMappingPending,
	}
	_, err := d.CreatePending(m)
	require.NoError(t, err)
	m.CampaignID = 9
	m.TargetNumber = "1"
	m.Status = model.MigrationMappingMigrated
	require.NoError(t, d.Save(m))

	got, err := d.Find("gitlab", "src/app", model.MigrationObjectIssue, "1")
	require.NoError(t, err)
	require.EqualValues(t, 9, got.CampaignID)

	rows, err := d.ListByCampaign(context.Background(), 9)
	require.NoError(t, err)
	require.Len(t, rows, 1)
}
```

（若文件未导入 `context`/`require` 则补齐导入。）

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./repository -run 'TestMigration' -count=1`
Expected: FAIL（`NewMigrationCampaignRepository` 等未定义）

- [ ] **Step 3: 实现仓储层**

`repository/migration_repository.go`：

```go
package repository

import (
	"context"

	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
)

type MigrationCampaignRepository struct {
	base[model.MigrationCampaign, uint]
}

func NewMigrationCampaignRepository(db *gorm.DB) *MigrationCampaignRepository {
	return &MigrationCampaignRepository{base: newBase[model.MigrationCampaign, uint](db)}
}

func (r *MigrationCampaignRepository) Create(ctx context.Context, c *model.MigrationCampaign) error {
	return r.create(ctx, c)
}
func (r *MigrationCampaignRepository) Get(ctx context.Context, id uint) (*model.MigrationCampaign, error) {
	return r.getByID(ctx, id)
}
func (r *MigrationCampaignRepository) FindByKey(ctx context.Context, key string) (*model.MigrationCampaign, error) {
	return r.getByCondition(ctx, "`key` = ?", key)
}
func (r *MigrationCampaignRepository) Update(ctx context.Context, c *model.MigrationCampaign) error {
	return r.update(ctx, c)
}
func (r *MigrationCampaignRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
	_, err := r.updateFields(ctx, id, fields)
	return err
}
func (r *MigrationCampaignRepository) List(ctx context.Context, projectID uint, offset, limit int) ([]*model.MigrationCampaign, int64, error) {
	page := DefaultPagination(offset, limit)
	q := r.db.WithContext(ctx).Model(&model.MigrationCampaign{})
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []*model.MigrationCampaign
	if err := q.Order("id DESC").Offset(page.Offset).Limit(page.Limit).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

type MigrationRepoRepository struct {
	base[model.MigrationRepo, uint]
}

func NewMigrationRepoRepository(db *gorm.DB) *MigrationRepoRepository {
	return &MigrationRepoRepository{base: newBase[model.MigrationRepo, uint](db)}
}

func (r *MigrationRepoRepository) Create(ctx context.Context, m *model.MigrationRepo) error {
	return r.create(ctx, m)
}
func (r *MigrationRepoRepository) Get(ctx context.Context, id uint) (*model.MigrationRepo, error) {
	return r.getByID(ctx, id)
}
func (r *MigrationRepoRepository) FindByCampaignAndSource(ctx context.Context, campaignID uint, sourceRepoKey string) (*model.MigrationRepo, error) {
	return r.getByCondition(ctx, "campaign_id = ? AND source_repo_key = ?", campaignID, sourceRepoKey)
}
func (r *MigrationRepoRepository) ListByCampaign(ctx context.Context, campaignID uint) ([]*model.MigrationRepo, error) {
	var out []*model.MigrationRepo
	err := r.db.WithContext(ctx).Where("campaign_id = ?", campaignID).Order("id ASC").Find(&out).Error
	return out, err
}
func (r *MigrationRepoRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
	_, err := r.updateFields(ctx, id, fields)
	return err
}

type MigrationRunRepository struct {
	base[model.MigrationRun, uint]
}

func NewMigrationRunRepository(db *gorm.DB) *MigrationRunRepository {
	return &MigrationRunRepository{base: newBase[model.MigrationRun, uint](db)}
}

func (r *MigrationRunRepository) Create(ctx context.Context, run *model.MigrationRun) error {
	return r.create(ctx, run)
}
func (r *MigrationRunRepository) Update(ctx context.Context, run *model.MigrationRun) error {
	return r.update(ctx, run)
}
func (r *MigrationRunRepository) ListByCampaign(ctx context.Context, campaignID, repoID uint, offset, limit int) ([]*model.MigrationRun, int64, error) {
	page := DefaultPagination(offset, limit)
	q := r.db.WithContext(ctx).Model(&model.MigrationRun{}).Where("campaign_id = ?", campaignID)
	if repoID > 0 {
		q = q.Where("repo_id = ?", repoID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []*model.MigrationRun
	if err := q.Order("id DESC").Offset(page.Offset).Limit(page.Limit).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, total, nil
}
```

`repository/migration_mapping_repository.go`：`Save` 的 `DoUpdates` 增加 `"campaign_id": m.CampaignID,`；新增方法：

```go
// ListByCampaign 列出活动内全部对象映射(M2 回扫/门禁用)。
func (d *MigrationMappingRepository) ListByCampaign(ctx context.Context, campaignID uint) ([]model.MigrationMapping, error) {
	var ms []model.MigrationMapping
	err := d.db.WithContext(ctx).Where("campaign_id = ?", campaignID).Find(&ms).Error
	return ms, err
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./repository -run 'TestMigration' -count=1`
Expected: PASS

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add repository/migration_repository.go repository/migration_repository_test.go repository/migration_mapping_repository.go repository/migration_mapping_repository_test.go
git commit -m "feat: migration repositories and mapping campaign scope"
```

---

### Task 4: core `migration` 纯逻辑包（状态机 + refs Parity + 报告）

**Files:**
- Create: `migration/state.go`, `migration/parity.go`, `migration/report.go`
- Test: `migration/state_test.go`, `migration/parity_test.go`

**Interfaces:**
- Consumes: Task 2 的阶段常量。
- Produces:
  - `migration.CanTransition(from, to string) bool`
  - `migration.Check`、`CheckPass/CheckFail/CheckWarn/CheckSkip`、`ParityReport`、`BuildParityReport(checks []Check) *ParityReport`、`MergeParityReports(reports ...*ParityReport) *ParityReport`、`RefSnapshot`、`CompareRefs(src, tgt RefSnapshot) []Check`
  - `migration.PrepareReport`/`PrepareRepoReport`、`migration.CutoverReport`/`CutoverRepoReport`

- [ ] **Step 1: 写失败测试** — `migration/state_test.go`

```go
package migration

import (
	"testing"

	"github.com/yi-nology/git-ferry-core/model"
)

func TestCanTransition(t *testing.T) {
	cases := []struct {
		from, to string
		want     bool
	}{
		{model.MigrationPhasePrepare, model.MigrationPhaseDualWrite, true},
		{model.MigrationPhasePrepare, model.MigrationPhaseCompleted, false},
		{model.MigrationPhaseDualWrite, model.MigrationPhaseVerifying, true},
		{model.MigrationPhaseVerifying, model.MigrationPhaseDualWrite, true},
		{model.MigrationPhaseVerifying, model.MigrationPhaseCutover, true},
		{model.MigrationPhaseCutover, model.MigrationPhaseCompleted, true},
		{model.MigrationPhaseCutover, model.MigrationPhaseDualWrite, true},
		{model.MigrationPhaseCutover, model.MigrationPhaseVerifying, true},
		{model.MigrationPhaseCompleted, model.MigrationPhaseDualWrite, false},
		{model.MigrationPhaseDualWrite, model.MigrationPhaseDualWrite, false},
	}
	for _, tc := range cases {
		if got := CanTransition(tc.from, tc.to); got != tc.want {
			t.Errorf("CanTransition(%s, %s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}
```

`migration/parity_test.go`：

```go
package migration

import (
	"testing"
)

func TestCompareRefs(t *testing.T) {
	src := RefSnapshot{
		DefaultBranch: "main",
		Branches:      map[string]string{"main": "aaa", "dev": "bbb"},
		Tags:          map[string]string{"v1.0.0": "ccc"},
	}
	checks := CompareRefs(src, src)
	rep := BuildParityReport(checks)
	if !rep.Passed || len(rep.Blocking) != 0 {
		t.Fatalf("identical refs must pass: %+v", rep)
	}

	tgt := RefSnapshot{
		DefaultBranch: "master",
		Branches:      map[string]string{"main": "zzz", "extra": "ddd"},
		Tags:          map[string]string{"v1.0.0": "eee"},
	}
	rep = BuildParityReport(CompareRefs(src, tgt))
	if rep.Passed {
		t.Fatal("divergent refs must fail")
	}
	// 期望堵住:default_branch、branch:main、branch:dev(缺)、branch:extra、tag:v1.0.0
	if len(rep.Blocking) != 5 {
		t.Fatalf("blocking = %d (%v), want 5", len(rep.Blocking), rep.Blocking)
	}
}

func TestMergeParityReports(t *testing.T) {
	a := BuildParityReport([]Check{{Category: "refs", Key: "a", Status: CheckWarn, Detail: "warn-a"}})
	b := BuildParityReport([]Check{{Category: "refs", Key: "b", Status: CheckFail, Detail: "boom"}})
	merged := MergeParityReports(a, b)
	if merged.Passed {
		t.Fatal("merged report must be failed when any child fails")
	}
	if len(merged.Warnings) != 1 || len(merged.Blocking) != 1 {
		t.Fatalf("merged warnings=%v blocking=%v", merged.Warnings, merged.Blocking)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./migration -count=1`
Expected: FAIL（包不存在/符号未定义）

- [ ] **Step 3: 实现**

`migration/state.go`：

```go
package migration

import "github.com/yi-nology/git-ferry-core/model"

// allowedTransitions 阶段转换白名单(设计 §6.1)。
var allowedTransitions = map[string][]string{
	model.MigrationPhasePrepare:   {model.MigrationPhaseDualWrite, model.MigrationPhaseRolledBack},
	model.MigrationPhaseDualWrite: {model.MigrationPhaseVerifying, model.MigrationPhaseRolledBack},
	model.MigrationPhaseVerifying: {model.MigrationPhaseCutover, model.MigrationPhaseDualWrite, model.MigrationPhaseRolledBack},
	model.MigrationPhaseCutover: {
		model.MigrationPhaseCompleted, model.MigrationPhaseDualWrite,
		model.MigrationPhaseVerifying, // 归档冻结前失败/中止:源仓未被改动,回到 verifying 可重试
		model.MigrationPhaseFailed, model.MigrationPhaseRolledBack,
	},
	model.MigrationPhaseRolledBack: {model.MigrationPhasePrepare},
}

// CanTransition 判断阶段转换是否合法;同态转换不合法(由调用方判等跳过)。
func CanTransition(from, to string) bool {
	for _, next := range allowedTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}
```

`migration/parity.go`：

```go
package migration

import (
	"fmt"
	"sort"
	"time"
)

// Check 状态常量。
const (
	CheckPass = "pass"
	CheckFail = "fail"
	CheckWarn = "warn"
	CheckSkip = "skip"
)

// Check 一条一致性校验结果。
type Check struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

// ParityReport 一致性报告(单仓库对或活动合并结果)。
type ParityReport struct {
	GeneratedAt time.Time `json:"generated_at"`
	Stale       bool      `json:"stale"`
	Passed      bool      `json:"passed"`
	Checks      []Check   `json:"checks"`
	Blocking    []string  `json:"blocking,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
	Unsupported []string  `json:"unsupported,omitempty"`
}

// BuildParityReport 按 checks 生成报告:任一 CheckFail => Passed=false。
func BuildParityReport(checks []Check) *ParityReport {
	rep := &ParityReport{GeneratedAt: time.Now().UTC(), Checks: checks, Passed: true}
	for _, c := range checks {
		switch c.Status {
		case CheckFail:
			rep.Passed = false
			rep.Blocking = append(rep.Blocking, fmt.Sprintf("%s/%s: %s", c.Category, c.Key, c.Detail))
		case CheckWarn:
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s/%s: %s", c.Category, c.Key, c.Detail))
		}
	}
	return rep
}

// MergeParityReports 合并多个仓库对的报告(活动级报告)。
func MergeParityReports(reports ...*ParityReport) *ParityReport {
	out := &ParityReport{GeneratedAt: time.Now().UTC(), Passed: true}
	for _, r := range reports {
		if r == nil {
			continue
		}
		out.Checks = append(out.Checks, r.Checks...)
		out.Blocking = append(out.Blocking, r.Blocking...)
		out.Warnings = append(out.Warnings, r.Warnings...)
		out.Unsupported = append(out.Unsupported, r.Unsupported...)
		if !r.Passed {
			out.Passed = false
		}
	}
	return out
}

// RefSnapshot 源/目标仓库的引用快照。
type RefSnapshot struct {
	DefaultBranch string            `json:"default_branch"`
	Branches      map[string]string `json:"branches"`
	Tags          map[string]string `json:"tags"`
}

// CompareRefs 比较源/目标 refs:缺失、SHA 不一致、目标多出 branch/tag、默认分支不一致都算 fail。
func CompareRefs(src, tgt RefSnapshot) []Check {
	var checks []Check
	if src.DefaultBranch != tgt.DefaultBranch {
		checks = append(checks, Check{Category: "refs", Key: "default_branch", Status: CheckFail,
			Detail: fmt.Sprintf("source=%q target=%q", src.DefaultBranch, tgt.DefaultBranch)})
	} else {
		checks = append(checks, Check{Category: "refs", Key: "default_branch", Status: CheckPass})
	}
	for _, name := range sortedStringKeys(src.Branches) {
		want := src.Branches[name]
		got, ok := tgt.Branches[name]
		switch {
		case !ok:
			checks = append(checks, Check{Category: "refs", Key: "branch:" + name, Status: CheckFail, Detail: "missing on target"})
		case got != want:
			checks = append(checks, Check{Category: "refs", Key: "branch:" + name, Status: CheckFail,
				Detail: fmt.Sprintf("source=%s target=%s", want, got)})
		default:
			checks = append(checks, Check{Category: "refs", Key: "branch:" + name, Status: CheckPass})
		}
	}
	for _, name := range sortedStringKeys(tgt.Branches) {
		if _, ok := src.Branches[name]; !ok {
			checks = append(checks, Check{Category: "refs", Key: "branch:" + name, Status: CheckFail, Detail: "exists only on target"})
		}
	}
	for _, name := range sortedStringKeys(src.Tags) {
		want := src.Tags[name]
		got, ok := tgt.Tags[name]
		switch {
		case !ok:
			checks = append(checks, Check{Category: "refs", Key: "tag:" + name, Status: CheckFail, Detail: "missing on target"})
		case got != want:
			checks = append(checks, Check{Category: "refs", Key: "tag:" + name, Status: CheckFail,
				Detail: fmt.Sprintf("source=%s target=%s", want, got)})
		default:
			checks = append(checks, Check{Category: "refs", Key: "tag:" + name, Status: CheckPass})
		}
	}
	for _, name := range sortedStringKeys(tgt.Tags) {
		if _, ok := src.Tags[name]; !ok {
			checks = append(checks, Check{Category: "refs", Key: "tag:" + name, Status: CheckFail, Detail: "exists only on target"})
		}
	}
	return checks
}

func sortedStringKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
```

`migration/report.go`：

```go
package migration

// PrepareRepoReport 单个仓库对的 prepare 结果。
type PrepareRepoReport struct {
	RepoID        uint   `json:"repo_id"`
	SourceRepoKey string `json:"source_repo_key"`
	TargetRepoKey string `json:"target_repo_key"`
	SeedTaskKey   string `json:"seed_task_key,omitempty"`
	Seeded        bool   `json:"seeded"`
	Error         string `json:"error,omitempty"`
}

// PrepareReport 一次 PrepareMigration 的汇总。
type PrepareReport struct {
	CampaignID uint                `json:"campaign_id"`
	Passed     bool                `json:"passed"`
	Repos      []PrepareRepoReport `json:"repos"`
}

// CutoverRepoReport 单个仓库对的 cutover 结果。
type CutoverRepoReport struct {
	RepoID         uint          `json:"repo_id"`
	SourceRepoKey  string        `json:"source_repo_key"`
	TargetRepoKey  string        `json:"target_repo_key"`
	Frozen         bool          `json:"frozen"`
	Parity         *ParityReport `json:"parity,omitempty"`
	TargetWritable bool          `json:"target_writable"`
	Error          string        `json:"error,omitempty"`
}

// CutoverReport 一次 CutoverMigration 的汇总。
type CutoverReport struct {
	CampaignID uint                `json:"campaign_id"`
	Completed  bool                `json:"completed"`
	Repos      []CutoverRepoReport `json:"repos"`
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./migration -count=1`
Expected: PASS

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add migration/state.go migration/state_test.go migration/parity.go migration/parity_test.go migration/report.go
git commit -m "feat: migration phase transitions and refs parity"
```

---

### Task 5: core Service 活动/仓库对 CRUD 与接线

**Files:**
- Create: `service/migration_service.go`
- Modify: `service/service.go`（Service 字段 + NewService 接线）
- Modify: `service/bootstrap.go`（appRepositories 字段 + initRepositories）
- Modify: `service/wiring_test.go`（断言新仓储接线）
- Create: `service/migration_test_helpers_test.go`
- Test: `service/migration_service_test.go`

**Interfaces:**
- Consumes: Task 2/3/4 的模型、仓储、`migration.CanTransition`。
- Produces（Service 方法，供 Task 6/7/8 与壳层调用）：
  - `CreateMigrationCampaign(ctx, req *model.CreateMigrationCampaignRequest) (*model.MigrationCampaign, error)`
  - `ListMigrationCampaigns(ctx, projectID uint, offset, limit int) ([]*model.MigrationCampaign, int64, error)`
  - `GetMigrationCampaign(ctx, id uint) (*model.MigrationCampaign, error)`
  - `UpdateMigrationCampaign(ctx, id uint, req *model.UpdateMigrationCampaignRequest) (*model.MigrationCampaign, error)`
  - `AddMigrationRepo(ctx, campaignID uint, req *model.AddMigrationRepoRequest) (*model.MigrationRepo, error)`
  - `ListMigrationRuns(ctx, campaignID, repoID uint, offset, limit int) ([]*model.MigrationRun, int64, error)`
  - sentinel: `ErrMigrationNotFound`、`ErrMigrationMetadataUnsupported`
  - Service 字段：`migrationCampaigns`、`migrationRepos`、`migrationRuns`、`migPlatform migrationPlatform`、`migGit migrationGitSyncer`、`migOps migrationOps`
  - 测试夹具：`newMigrationTestService(t) (*Service, *fakeMigrationPlatform, *fakeMigrationGitSyncer)`、`fakeMigrationPlatform`、`fakeMigrationGitSyncer`（接口定义在本 Task 的 `service/migration_platform.go` 中，见 Step 3）

- [ ] **Step 1: 写失败测试** — `service/migration_test_helpers_test.go`

```go
package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/migration"
	"github.com/yi-nology/git-ferry-core/model"
	sdkmodel "github.com/yi-nology/go-git-platform/model"
	"github.com/oekit/pkg/errors"
)

type fakeMigrationPlatform struct {
	repoByPath      map[string]*sdkmodel.PlatformRepo
	branchesByPath  map[string][]*sdkmodel.PlatformBranch
	refsByPath      map[string]migration.RefSnapshot
	created         *sdkmodel.PlatformRepo
	webhookID       int64
	webhooks        []string
	deletedWebhooks []int64
	archived        []string
	unarchived      []string
	archiveErr      error
}

func newFakeMigrationPlatform() *fakeMigrationPlatform {
	return &fakeMigrationPlatform{
		repoByPath:     map[string]*sdkmodel.PlatformRepo{},
		branchesByPath: map[string][]*sdkmodel.PlatformBranch{},
		refsByPath:     map[string]migration.RefSnapshot{},
		webhookID:      77,
	}
}

func (f *fakeMigrationPlatform) CheckRepo(_ context.Context, _ *model.Platform, owner, repo string) (*sdkmodel.PlatformRepo, error) {
	r, ok := f.repoByPath[owner+"/"+repo]
	if !ok {
		return nil, errors.New("repo not found")
	}
	return r, nil
}

func (f *fakeMigrationPlatform) CreateRepo(_ context.Context, _ *model.Platform, owner, name string) (*sdkmodel.PlatformRepo, error) {
	if f.created == nil {
		return nil, errors.New("no created repo fixture")
	}
	f.repoByPath[owner+"/"+name] = f.created
	return f.created, nil
}

func (f *fakeMigrationPlatform) ListBranches(_ context.Context, _ *model.Platform, owner, repo string) ([]*sdkmodel.PlatformBranch, error) {
	return f.branchesByPath[owner+"/"+repo], nil
}

func (f *fakeMigrationPlatform) CreateWebhook(_ context.Context, _ *model.Platform, _, _, _, _ string, _ []string) (*sdkmodel.PlatformWebhook, error) {
	f.webhooks = append(f.webhooks, "created")
	return &sdkmodel.PlatformWebhook{ID: f.webhookID}, nil
}

func (f *fakeMigrationPlatform) DeleteWebhook(_ context.Context, _ *model.Platform, _, _ string, id int64) error {
	f.deletedWebhooks = append(f.deletedWebhooks, id)
	return nil
}

func (f *fakeMigrationPlatform) ArchiveRepo(_ context.Context, _ *model.Platform, owner, repo string) error {
	if f.archiveErr != nil {
		return f.archiveErr
	}
	f.archived = append(f.archived, owner+"/"+repo)
	return nil
}

func (f *fakeMigrationPlatform) UnarchiveRepo(_ context.Context, _ *model.Platform, owner, repo string) error {
	f.unarchived = append(f.unarchived, owner+"/"+repo)
	return nil
}

func (f *fakeMigrationPlatform) CollectRefs(_ context.Context, _ *model.Platform, owner, repo string) (migration.RefSnapshot, error) {
	return f.refsByPath[owner+"/"+repo], nil
}

type fakeMigrationGitSyncer struct {
	ran      []string
	disabled []string
}

func (f *fakeMigrationGitSyncer) RunAndWait(_ context.Context, taskKey string) error {
	f.ran = append(f.ran, taskKey)
	return nil
}

func (f *fakeMigrationGitSyncer) Disable(_ context.Context, taskKey string) error {
	f.disabled = append(f.disabled, taskKey)
	return nil
}

func newMigrationTestService(t *testing.T) (*Service, *fakeMigrationPlatform, *fakeMigrationGitSyncer) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	cfg := &model.Config{
		Database: model.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "mig.db")},
		Git:      model.GitConfig{TempDir: t.TempDir()},
	}
	svc, err := NewService(cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Stop)

	fp := newFakeMigrationPlatform()
	fg := &fakeMigrationGitSyncer{}
	svc.migPlatform = fp
	svc.migGit = fg
	svc.migOps = &migrationTestOps{svc: svc}
	return svc, fp, fg
}

// migrationTestOps 测试用:跳过真实时间等待。
type migrationTestOps struct{ svc *Service }

func (o *migrationTestOps) WaitTaskRun(_ context.Context, _ string, _ time.Time) error { return nil }
```

`service/migration_service_test.go`：

```go
package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yi-nology/git-ferry-core/model"
)

func seedMigrationPlatforms(t *testing.T, svc *Service) (*model.Platform, *model.Platform, *model.Repo) {
	t.Helper()
	src := &model.Platform{Key: "src-gl", Name: "src", Type: model.PlatformTypeGitLab,
		InstanceURL: "old.gitlab.example", APIURL: "https://old.gitlab.example/api/v4"}
	tgt := &model.Platform{Key: "tgt-gl", Name: "tgt", Type: model.PlatformTypeGitLab,
		InstanceURL: "new.gitlab.example", APIURL: "https://new.gitlab.example/api/v4"}
	require.NoError(t, svc.db.Create(src).Error)
	require.NoError(t, svc.db.Create(tgt).Error)
	repo := &model.Repo{Key: "src/app", ProjectID: 1, Name: "app", PlatformID: src.ID,
		Platform: model.PlatformTypeGitLab, PlatformOwner: "src-group", PlatformRepo: "app"}
	require.NoError(t, svc.db.Create(repo).Error)
	return src, tgt, repo
}

func TestCreateMigrationCampaignAndAddRepo(t *testing.T) {
	svc, _, _ := newMigrationTestService(t)
	ctx := context.Background()
	src, tgt, repo := seedMigrationPlatforms(t, svc)

	c, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID: 1, Name: "m1", SourcePlatformID: src.ID, TargetPlatformID: tgt.ID,
		CallbackURL: "https://ferry.example/api/webhook/receive/src/app",
	})
	require.NoError(t, err)
	require.Equal(t, model.MigrationPhasePrepare, c.Phase)
	require.NotEmpty(t, c.Key)

	_, err = svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		Name: "same-instance", SourcePlatformID: src.ID, TargetPlatformID: src.ID,
	})
	require.Error(t, err, "source and target must be different platforms")

	mr, err := svc.AddMigrationRepo(ctx, c.ID, &model.AddMigrationRepoRequest{
		SourceRepoKey: repo.Key, TargetOwner: "dst-group", TargetName: "app",
	})
	require.NoError(t, err)
	require.Equal(t, model.MigrationRepoStatePending, mr.State)
	require.Equal(t, "dst-group", mr.TargetOwner)

	_, err = svc.AddMigrationRepo(ctx, c.ID, &model.AddMigrationRepoRequest{
		SourceRepoKey: repo.Key, TargetOwner: "dst-group", TargetName: "app",
	})
	require.Error(t, err, "duplicate source repo in same campaign must be rejected")

	upd, err := svc.UpdateMigrationCampaign(ctx, c.ID, &model.UpdateMigrationCampaignRequest{Name: "renamed"})
	require.NoError(t, err)
	require.Equal(t, "renamed", upd.Name)
}

func TestCreateMigrationCampaign_RejectsNonGitLab(t *testing.T) {
	svc, _, _ := newMigrationTestService(t)
	ctx := context.Background()
	gh1 := &model.Platform{Key: "gh1", Name: "gh1", Type: model.PlatformTypeGitHub,
		InstanceURL: "github.com", APIURL: "https://api.github.com"}
	gh2 := &model.Platform{Key: "gh2", Name: "gh2", Type: model.PlatformTypeGitHub,
		InstanceURL: "ghe.example.com", APIURL: "https://ghe.example.com/api/v3"}
	require.NoError(t, svc.db.Create(gh1).Error)
	require.NoError(t, svc.db.Create(gh2).Error)
	_, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		Name: "bad", SourcePlatformID: gh1.ID, TargetPlatformID: gh2.ID,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "GitLab -> GitLab")
}
```

另外在 `service/wiring_test.go` 的 `TestNewService_WiresAllStores` 中追加断言：

```go
	assert.NotNil(t, svc.migrationCampaigns, "migration campaigns Repository 必须接线")
	assert.NotNil(t, svc.migrationRepos, "migration repos Repository 必须接线")
	assert.NotNil(t, svc.migrationRuns, "migration runs Repository 必须接线")
	assert.NotNil(t, svc.migPlatform, "migration platform adapter 必须接线")
	assert.NotNil(t, svc.migGit, "migration git syncer 必须接线")
	assert.NotNil(t, svc.migOps, "migration ops 必须接线")
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestCreateMigrationCampaign|TestNewService_WiresAllStores' -count=1`
Expected: FAIL（`svc.migrationCampaigns` / `migPlatform` 等字段未定义）

- [ ] **Step 3: 添加 Service 字段、接口与接线**

`service/service.go` 结构体新增字段（放在 `migrationMappings` 字段后）：

```go
	// migrationCampaigns / migrationRepos / migrationRuns 搬迁活动编排域仓储。
	migrationCampaigns *repository.MigrationCampaignRepository
	migrationRepos     *repository.MigrationRepoRepository
	migrationRuns      *repository.MigrationRunRepository
	// migPlatform / migGit / migOps 搬迁编排的平台适配与同步执行缝(测试可注入)。
	migPlatform migrationPlatform
	migGit      migrationGitSyncer
	migOps      migrationOps
```

`service/bootstrap.go`：

`appRepositories` 增加：

```go
	migrationCampaign *repository.MigrationCampaignRepository
	migrationRepoPair *repository.MigrationRepoRepository
	migrationRun      *repository.MigrationRunRepository
```

`initRepositories` 返回字面量中增加：

```go
		migrationCampaign: repository.NewMigrationCampaignRepository(db),
		migrationRepoPair: repository.NewMigrationRepoRepository(db),
		migrationRun:      repository.NewMigrationRunRepository(db),
```

`service/service.go` 的 `NewService`：`svc := &Service{...}` 字面量中增加：

```go
		migrationCampaigns: repositories.migrationCampaign,
		migrationRepos:     repositories.migrationRepoPair,
		migrationRuns:      repositories.migrationRun,
```

并在 `svc.guard = guard` 之后（`svc` 指针已存在处）增加：

```go
	svc.migPlatform = &sdkMigrationPlatform{svc: svc}
	svc.migGit = &defaultMigrationGitSyncer{svc: svc}
	svc.migOps = &sdkMigrationOps{svc: svc}
```

`service/migration_platform.go`：

```go
package service

import (
	"context"
	"fmt"
	"time"

	"github.com/oekit/pkg/errors"
	"github.com/yi-nology/git-ferry-core/migration"
	"github.com/yi-nology/git-ferry-core/model"
	sdkmodel "github.com/yi-nology/go-git-platform/model"
	sdkprov "github.com/yi-nology/go-git-platform/provider"
)

// migrationPlatform 搬迁编排对平台侧的最小操作面(默认真实实现走 SDK,测试注入 fake)。
type migrationPlatform interface {
	CheckRepo(ctx context.Context, p *model.Platform, owner, repo string) (*sdkmodel.PlatformRepo, error)
	CreateRepo(ctx context.Context, p *model.Platform, owner, name string) (*sdkmodel.PlatformRepo, error)
	ListBranches(ctx context.Context, p *model.Platform, owner, repo string) ([]*sdkmodel.PlatformBranch, error)
	CreateWebhook(ctx context.Context, p *model.Platform, owner, repo, url, secret string, events []string) (*sdkmodel.PlatformWebhook, error)
	DeleteWebhook(ctx context.Context, p *model.Platform, owner, repo string, id int64) error
	ArchiveRepo(ctx context.Context, p *model.Platform, owner, repo string) error
	UnarchiveRepo(ctx context.Context, p *model.Platform, owner, repo string) error
	CollectRefs(ctx context.Context, p *model.Platform, owner, repo string) (migration.RefSnapshot, error)
}

// migrationGitSyncer 搬迁编排触发/停止托管同步任务的最小面(测试可注入)。
type migrationGitSyncer interface {
	RunAndWait(ctx context.Context, taskKey string) error
	Disable(ctx context.Context, taskKey string) error
}

// migrationOps 阻塞等待类操作的缝(测试注入 no-op,避免真等待)。
type migrationOps interface {
	WaitTaskRun(ctx context.Context, taskKey string, since time.Time) error
}

type sdkMigrationOps struct{ svc *Service }

func (o *sdkMigrationOps) WaitTaskRun(ctx context.Context, taskKey string, since time.Time) error {
	return o.svc.waitTaskRunSuccess(ctx, taskKey, since)
}

type sdkMigrationPlatform struct{ svc *Service }

func (m *sdkMigrationPlatform) prov(p *model.Platform) (sdkprov.Provider, error) {
	return m.svc.ProviderForPlatform(p, "")
}

func (m *sdkMigrationPlatform) CheckRepo(ctx context.Context, p *model.Platform, owner, repo string) (*sdkmodel.PlatformRepo, error) {
	prov, err := m.prov(p)
	if err != nil {
		return nil, err
	}
	return prov.GetRepo(ctx, owner, repo)
}

func (m *sdkMigrationPlatform) CreateRepo(ctx context.Context, p *model.Platform, owner, name string) (*sdkmodel.PlatformRepo, error) {
	prov, err := m.prov(p)
	if err != nil {
		return nil, err
	}
	return prov.CreateRepo(ctx, owner, sdkprov.CreateRepoOptions{Name: name, AutoInit: false})
}

func (m *sdkMigrationPlatform) ListBranches(ctx context.Context, p *model.Platform, owner, repo string) ([]*sdkmodel.PlatformBranch, error) {
	prov, err := m.prov(p)
	if err != nil {
		return nil, err
	}
	return prov.ListBranches(ctx, owner, repo)
}

func (m *sdkMigrationPlatform) CreateWebhook(ctx context.Context, p *model.Platform, owner, repo, url, secret string, events []string) (*sdkmodel.PlatformWebhook, error) {
	prov, err := m.prov(p)
	if err != nil {
		return nil, err
	}
	return prov.CreateWebhook(ctx, sdkprov.CreateWebhookOptions{Owner: owner, Repo: repo, URL: url, Secret: secret, Events: events})
}

func (m *sdkMigrationPlatform) DeleteWebhook(ctx context.Context, p *model.Platform, owner, repo string, id int64) error {
	prov, err := m.prov(p)
	if err != nil {
		return err
	}
	return prov.DeleteWebhook(ctx, owner, repo, id)
}

func (m *sdkMigrationPlatform) ArchiveRepo(ctx context.Context, p *model.Platform, owner, repo string) error {
	prov, err := m.prov(p)
	if err != nil {
		return err
	}
	am, ok := prov.(sdkprov.ArchiveManager)
	if !ok {
		return fmt.Errorf("platform type %s does not support archive", p.Type)
	}
	return am.ArchiveRepo(ctx, owner, repo)
}

func (m *sdkMigrationPlatform) UnarchiveRepo(ctx context.Context, p *model.Platform, owner, repo string) error {
	prov, err := m.prov(p)
	if err != nil {
		return err
	}
	am, ok := prov.(sdkprov.ArchiveManager)
	if !ok {
		return fmt.Errorf("platform type %s does not support unarchive", p.Type)
	}
	return am.UnarchiveRepo(ctx, owner, repo)
}

func (m *sdkMigrationPlatform) CollectRefs(ctx context.Context, p *model.Platform, owner, repo string) (migration.RefSnapshot, error) {
	prov, err := m.prov(p)
	if err != nil {
		return migration.RefSnapshot{}, err
	}
	info, err := prov.GetRepo(ctx, owner, repo)
	if err != nil {
		return migration.RefSnapshot{}, errors.Wrap(err, "get repo for refs")
	}
	snap := migration.RefSnapshot{
		DefaultBranch: info.DefaultBranch,
		Branches:      map[string]string{},
		Tags:          map[string]string{},
	}
	branches, err := prov.ListBranches(ctx, owner, repo)
	if err != nil {
		return migration.RefSnapshot{}, errors.Wrap(err, "list branches")
	}
	for _, b := range branches {
		commits, cerr := prov.ListCommits(ctx, owner, repo, sdkprov.ListCommitsOptions{
			Branch: b.Name, Page: 1, PerPage: 1,
		})
		if cerr != nil {
			return migration.RefSnapshot{}, errors.Wrap(cerr, "list head commit for branch "+b.Name)
		}
		if len(commits) > 0 {
			snap.Branches[b.Name] = commits[0].SHA
		}
	}
	tags, err := prov.ListTags(ctx, owner, repo)
	if err != nil {
		return migration.RefSnapshot{}, errors.Wrap(err, "list tags")
	}
	for _, t := range tags {
		snap.Tags[t.Name] = t.Commit
	}
	return snap, nil
}

type defaultMigrationGitSyncer struct{ svc *Service }

func (g *defaultMigrationGitSyncer) RunAndWait(ctx context.Context, taskKey string) error {
	since := time.Now().Add(-time.Second)
	if err := g.svc.RunTask(ctx, taskKey); err != nil {
		return err
	}
	return g.svc.migOps.WaitTaskRun(ctx, taskKey, since)
}

func (g *defaultMigrationGitSyncer) Disable(ctx context.Context, taskKey string) error {
	disabled := false
	_, err := g.svc.UpdateTask(ctx, &model.UpdateTaskRequest{Key: taskKey, Enabled: &disabled})
	return err
}

const migrationTaskWaitTimeout = 30 * time.Minute

func (s *Service) waitTaskRunSuccess(ctx context.Context, taskKey string, since time.Time) error {
	deadline := time.NewTimer(migrationTaskWaitTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		runs, _, err := s.ListHistory(ctx, taskKey, 0, 5)
		if err != nil {
			return err
		}
		for _, r := range runs {
			if r.CreatedAt.Before(since) {
				continue
			}
			switch r.Status {
			case model.StatusSuccess:
				return nil
			case model.StatusFailed:
				return errors.Errorf("migration sync task %s failed: %s", taskKey, r.ErrorMessage)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("wait migration sync task timeout")
		case <-ticker.C:
		}
	}
}
```

`service/migration_service.go`：

```go
package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/stringx"

	"github.com/yi-nology/git-ferry-core/migration"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
)

var (
	// ErrMigrationNotFound 搬迁活动不存在。
	ErrMigrationNotFound = errors.New("migration campaign not found")
	// ErrMigrationMetadataUnsupported M1 仅支持 Git 双写(设计 §16);M2 移除该闸门。
	ErrMigrationMetadataUnsupported = errors.New("metadata dual-write is not available in M1: metadata_types must be empty")
)

func (s *Service) CreateMigrationCampaign(ctx context.Context, req *model.CreateMigrationCampaignRequest) (*model.MigrationCampaign, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, errors.New("name is required")
	}
	if req.SourcePlatformID == 0 || req.TargetPlatformID == 0 {
		return nil, errors.New("source_platform_id and target_platform_id are required")
	}
	if req.SourcePlatformID == req.TargetPlatformID {
		return nil, errors.New("source_platform_id and target_platform_id must differ (cross-instance migration)")
	}
	src, err := s.GetPlatformByID(ctx, req.SourcePlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load source platform")
	}
	tgt, err := s.GetPlatformByID(ctx, req.TargetPlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load target platform")
	}
	if src.Type != model.PlatformTypeGitLab || tgt.Type != model.PlatformTypeGitLab {
		return nil, fmt.Errorf("M1 migration supports GitLab -> GitLab only (got %s -> %s)", src.Type, tgt.Type)
	}
	if src.InstanceURL == tgt.InstanceURL {
		return nil, errors.New("source and target are the same GitLab instance; same-instance transfer is out of M1 scope")
	}
	policy := model.DefaultMigrationPolicy()
	policy.MetadataTypes = append([]string(nil), req.MetadataTypes...)
	policy.CallbackURL = req.CallbackURL
	if req.SeedStrategy != "" {
		if req.SeedStrategy != "api_replay" {
			return nil, fmt.Errorf("seed_strategy %q is not supported in M1 (only api_replay)", req.SeedStrategy)
		}
		policy.SeedStrategy = req.SeedStrategy
	}
	raw, err := policy.Marshal()
	if err != nil {
		return nil, err
	}
	projectID := req.ProjectID
	if projectID == 0 {
		projectID = model.DefaultProjectID
	}
	c := &model.MigrationCampaign{
		ProjectID: projectID, Key: "mig-" + stringx.UUIDv4(), Name: req.Name, Description: req.Description,
		SourcePlatformID: req.SourcePlatformID, TargetPlatformID: req.TargetPlatformID,
		Phase: model.MigrationPhasePrepare, Policy: raw,
	}
	if err := s.migrationCampaigns.Create(ctx, c); err != nil {
		return nil, errors.Wrap(err, "create migration campaign")
	}
	return c, nil
}

func (s *Service) ListMigrationCampaigns(ctx context.Context, projectID uint, offset, limit int) ([]*model.MigrationCampaign, int64, error) {
	return s.migrationCampaigns.List(ctx, projectID, offset, limit)
}

func (s *Service) GetMigrationCampaign(ctx context.Context, id uint) (*model.MigrationCampaign, error) {
	c, err := s.migrationCampaigns.Get(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrMigrationNotFound
		}
		return nil, err
	}
	return c, nil
}

func (s *Service) UpdateMigrationCampaign(ctx context.Context, id uint, req *model.UpdateMigrationCampaignRequest) (*model.MigrationCampaign, error) {
	c, err := s.GetMigrationCampaign(ctx, id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Name) != "" {
		c.Name = req.Name
	}
	c.Description = req.Description
	if err := s.migrationCampaigns.Update(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) AddMigrationRepo(ctx context.Context, campaignID uint, req *model.AddMigrationRepoRequest) (*model.MigrationRepo, error) {
	c, err := s.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if c.Phase != model.MigrationPhasePrepare {
		return nil, fmt.Errorf("repos can only be added while campaign phase=prepare (got %s)", c.Phase)
	}
	if req.SourceRepoKey == "" || req.TargetOwner == "" || req.TargetName == "" {
		return nil, errors.New("source_repo_key, target_owner and target_name are required")
	}
	src, err := s.GetRepo(ctx, req.SourceRepoKey)
	if err != nil {
		return nil, err
	}
	if src.PlatformID != c.SourcePlatformID {
		return nil, errors.New("source repo does not belong to the campaign source platform")
	}
	if _, err := s.migrationRepos.FindByCampaignAndSource(ctx, campaignID, req.SourceRepoKey); err == nil {
		return nil, errors.New("source repo already exists in this campaign")
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	mr := &model.MigrationRepo{
		CampaignID: campaignID, SourceRepoKey: req.SourceRepoKey,
		TargetOwner: req.TargetOwner, TargetName: req.TargetName,
		State: model.MigrationRepoStatePending,
	}
	if err := s.migrationRepos.Create(ctx, mr); err != nil {
		return nil, errors.Wrap(err, "create migration repo")
	}
	return mr, nil
}

func (s *Service) ListMigrationRuns(ctx context.Context, campaignID, repoID uint, offset, limit int) ([]*model.MigrationRun, int64, error) {
	return s.migrationRuns.ListByCampaign(ctx, campaignID, repoID, offset, limit)
}

// setCampaignPhase 校验转换并持久化阶段(同态幂等跳过)。
func (s *Service) setCampaignPhase(ctx context.Context, c *model.MigrationCampaign, to string) error {
	if c.Phase == to {
		return nil
	}
	if !migration.CanTransition(c.Phase, to) {
		return fmt.Errorf("invalid migration phase transition %s -> %s", c.Phase, to)
	}
	now := time.Now()
	fields := map[string]any{"phase": to}
	if to == model.MigrationPhaseDualWrite && c.StartedAt == nil {
		fields["started_at"] = &now
		c.StartedAt = &now
	}
	if to == model.MigrationPhaseCompleted {
		fields["completed_at"] = &now
		c.CompletedAt = &now
	}
	if err := s.migrationCampaigns.UpdateFields(ctx, c.ID, fields); err != nil {
		return err
	}
	c.Phase = to
	return nil
}

// startMigrationRun 记录一条运行中的 MigrationRun,返回运行记录。
func (s *Service) startMigrationRun(ctx context.Context, campaignID, repoID uint, kind, trigger string, summary string) (*model.MigrationRun, error) {
	now := time.Now()
	run := &model.MigrationRun{
		CampaignID: campaignID, RepoID: repoID, Kind: kind, Trigger: trigger,
		Status: model.MigrationRunStatusRunning, Summary: summary, StartedAt: &now,
	}
	if err := s.migrationRuns.Create(ctx, run); err != nil {
		return nil, errors.Wrap(err, "create migration run")
	}
	return run, nil
}

// finishMigrationRun 落终态与耗时。
func (s *Service) finishMigrationRun(ctx context.Context, run *model.MigrationRun, status, summary string, cause error) {
	now := time.Now()
	run.Status = status
	if summary != "" {
		run.Summary = summary
	}
	if cause != nil {
		run.Error = cause.Error()
	}
	run.FinishedAt = &now
	if run.StartedAt != nil {
		run.DurationMs = now.Sub(*run.StartedAt).Milliseconds()
	}
	_ = s.migrationRuns.Update(ctx, run)
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestCreateMigrationCampaign|TestNewService_WiresAllStores' -count=1`
Expected: PASS

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add service/migration_service.go service/migration_platform.go service/migration_test_helpers_test.go service/migration_service_test.go service/service.go service/bootstrap.go service/wiring_test.go
git commit -m "feat: migration campaign service CRUD and wiring"
```

---

### Task 6: core Service prepare（预检 + 建目标仓 + Git 种子 + webhook/规则接线）

**Files:**
- Create: `service/migration_prepare.go`
- Test: `service/migration_service_test.go`（追加）

**Interfaces:**
- Consumes: Task 5 的 Service 字段/接口与夹具；`s.CreateTask`、`s.GetTask`、`s.CreateRule`、`s.ListRules`、`s.repos.SetWebhookSecret`、`s.CreateRepo`（目标本地仓库记录）。
- Produces: `(s *Service) PrepareMigration(ctx, campaignID uint) (*migration.PrepareReport, error)`；`(s *Service) prepareRepo(...) error`。

- [ ] **Step 1: 写失败测试** — 追加到 `service/migration_service_test.go`

```go
func createMigrationCampaignWithRepo(t *testing.T, svc *Service, srcID, tgtID uint) *model.MigrationCampaign {
	t.Helper()
	ctx := context.Background()
	c, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID: 1, Name: "m1", SourcePlatformID: srcID, TargetPlatformID: tgtID,
		CallbackURL: "https://ferry.example/api/webhook/receive/src/app",
	})
	require.NoError(t, err)
	_, err = svc.AddMigrationRepo(ctx, c.ID, &model.AddMigrationRepoRequest{
		SourceRepoKey: "src/app", TargetOwner: "dst-group", TargetName: "app",
	})
	require.NoError(t, err)
	return c
}

func TestPrepareMigration_SeedsGitAndWiresWebhook(t *testing.T) {
	svc, fp, fg := newMigrationTestService(t)
	ctx := context.Background()
	src, tgt, _ := seedMigrationPlatforms(t, svc)
	fp.repoByPath["src-group/app"] = &sdkmodel.PlatformRepo{
		Owner: "src-group", Name: "app", CloneURL: "https://old.gitlab.example/src-group/app.git", DefaultBranch: "main",
	}
	fp.created = &sdkmodel.PlatformRepo{
		Owner: "dst-group", Name: "app", CloneURL: "https://new.gitlab.example/dst-group/app.git", DefaultBranch: "main",
	}
	fp.branchesByPath["dst-group/app"] = nil
	c := createMigrationCampaignWithRepo(t, svc, src.ID, tgt.ID)

	rep, err := svc.PrepareMigration(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, rep.Passed, "report: %+v", rep)

	got, err := svc.GetMigrationCampaign(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, model.MigrationPhaseDualWrite, got.Phase)

	mrs, err := svc.migrationRepos.ListByCampaign(ctx, c.ID)
	require.NoError(t, err)
	require.Len(t, mrs, 1)
	mr := mrs[0]
	require.Equal(t, model.MigrationPhaseDualWrite, mr.State)
	require.NotEmpty(t, mr.SyncTaskKey)
	require.NotEmpty(t, mr.TargetRepoKey)
	require.EqualValues(t, 77, mr.SourceWebhookID)
	require.Equal(t, []string{mr.SyncTaskKey}, fg.ran)

	task, err := svc.GetTask(ctx, mr.SyncTaskKey)
	require.NoError(t, err)
	require.Equal(t, "*", task.SourceBranch)
	require.Equal(t, "all", task.SyncMode)
	require.True(t, task.GitTags)
	require.True(t, task.GitPushPrune)
	require.True(t, task.Submodules)
	require.True(t, task.GitForce)
	require.Equal(t, "allow", task.ForcePushPolicy)
	require.Equal(t, "*/10 * * * *", task.Cron)

	rules, err := svc.ListRules(ctx, "src/app")
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, "push,branch.*,tag.*", rules[0].EventType)
	require.Equal(t, []string{mr.SyncTaskKey}, rules[0].GetTaskKeys())

	// 目标 Repo 记录已建
	tgtRepo, err := svc.GetRepo(ctx, mr.TargetRepoKey)
	require.NoError(t, err)
	require.Equal(t, tgt.ID, tgtRepo.PlatformID)
	require.Equal(t, "dst-group", tgtRepo.PlatformOwner)

	// prepare 可重入(已完成仓库对直接跳过,不再重复建任务/规则)
	rep2, err := svc.PrepareMigration(ctx, c.ID)
	require.Error(t, err, "prepare after dual_write must be rejected by phase guard")
	require.Nil(t, rep2)
}

func TestPrepareMigration_RejectsMetadataTypesInM1(t *testing.T) {
	svc, fp, _ := newMigrationTestService(t)
	ctx := context.Background()
	src, tgt, _ := seedMigrationPlatforms(t, svc)
	fp.repoByPath["src-group/app"] = &sdkmodel.PlatformRepo{Owner: "src-group", Name: "app", DefaultBranch: "main"}
	c, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID: 1, Name: "m1", SourcePlatformID: src.ID, TargetPlatformID: tgt.ID,
		MetadataTypes: []string{"issue"}, CallbackURL: "https://ferry.example/hook",
	})
	require.NoError(t, err)
	_, err = svc.AddMigrationRepo(ctx, c.ID, &model.AddMigrationRepoRequest{SourceRepoKey: "src/app", TargetOwner: "dst-group", TargetName: "app"})
	require.NoError(t, err)

	_, err = svc.PrepareMigration(ctx, c.ID)
	require.ErrorIs(t, err, ErrMigrationMetadataUnsupported)
}

func TestPrepareMigration_RejectsNonEmptyTarget(t *testing.T) {
	svc, fp, _ := newMigrationTestService(t)
	ctx := context.Background()
	src, tgt, _ := seedMigrationPlatforms(t, svc)
	fp.repoByPath["src-group/app"] = &sdkmodel.PlatformRepo{Owner: "src-group", Name: "app", DefaultBranch: "main"}
	fp.created = &sdkmodel.PlatformRepo{Owner: "dst-group", Name: "app", CloneURL: "https://new.gitlab.example/dst-group/app.git"}
	fp.branchesByPath["dst-group/app"] = []*sdkmodel.PlatformBranch{{Name: "main"}}
	c := createMigrationCampaignWithRepo(t, svc, src.ID, tgt.ID)

	rep, err := svc.PrepareMigration(ctx, c.ID)
	require.NoError(t, err)
	require.False(t, rep.Passed)
	require.Contains(t, rep.Repos[0].Error, "not empty")
	got, _ := svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhasePrepare, got.Phase)
}
```

（测试文件需补 `sdkmodel "github.com/yi-nology/go-git-platform/model"` 导入。）

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestPrepareMigration' -count=1`
Expected: FAIL（`PrepareMigration` 未定义）

- [ ] **Step 3: 实现 `PrepareMigration`**

`service/migration_prepare.go`：

```go
package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/ptrx"
	"github.com/oekit/pkg/stringx"

	"github.com/yi-nology/git-ferry-core/migration"
	"github.com/yi-nology/git-ferry-core/model"
)

// prepareWebhookEvents 迁移源仓订阅的 webhook 事件(与 GitLab adapter 的事件名一致)。
var prepareWebhookEvents = []string{"push", "tag_push", "issues", "merge_requests", "note"}

// PrepareMigration 执行 prepare 阶段:预检 + 目标仓准备 + Git 种子 + webhook/规则接线。
// 可重入:已完成(dual_write)的仓库对跳过;失败项记录在报告,活动保持 prepare。
func (s *Service) PrepareMigration(ctx context.Context, campaignID uint) (*migration.PrepareReport, error) {
	c, err := s.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if c.Phase != model.MigrationPhasePrepare {
		return nil, fmt.Errorf("prepare requires campaign phase=prepare (got %s)", c.Phase)
	}
	policy, err := model.ParseMigrationPolicy(c.Policy)
	if err != nil {
		return nil, err
	}
	if len(policy.MetadataTypes) != 0 {
		return nil, ErrMigrationMetadataUnsupported
	}
	if strings.TrimSpace(policy.CallbackURL) == "" {
		return nil, errors.New("policy.callback_url is required for source webhook")
	}
	srcPlat, err := s.GetPlatformByID(ctx, c.SourcePlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load source platform")
	}
	tgtPlat, err := s.GetPlatformByID(ctx, c.TargetPlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load target platform")
	}
	repos, err := s.migrationRepos.ListByCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if len(repos) == 0 {
		return nil, errors.New("campaign has no repos; add one first")
	}

	report := &migration.PrepareReport{CampaignID: c.ID, Passed: true}
	for _, mr := range repos {
		rr := migration.PrepareRepoReport{RepoID: mr.ID, SourceRepoKey: mr.SourceRepoKey, TargetRepoKey: mr.TargetRepoKey}
		if mr.State == model.MigrationPhaseDualWrite {
			rr.Seeded = true
			rr.SeedTaskKey = mr.SyncTaskKey
			report.Repos = append(report.Repos, rr)
			continue
		}
		if err := s.prepareRepo(ctx, c, policy, mr, srcPlat, tgtPlat); err != nil {
			rr.Error = err.Error()
			report.Passed = false
			_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
				"state": model.MigrationPhaseFailed, "last_error": err.Error(),
			})
			report.Repos = append(report.Repos, rr)
			continue
		}
		rr.Seeded = true
		rr.TargetRepoKey = mr.TargetRepoKey
		rr.SeedTaskKey = mr.SyncTaskKey
		report.Repos = append(report.Repos, rr)
	}
	if report.Passed {
		if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseDualWrite); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (s *Service) prepareRepo(ctx context.Context, c *model.MigrationCampaign, policy model.MigrationPolicy, mr *model.MigrationRepo, srcPlat, tgtPlat *model.Platform) error {
	run, err := s.startMigrationRun(ctx, c.ID, mr.ID, model.MigrationRunKindPreflight, "prepare", "")
	if err != nil {
		return err
	}
	if err := s.prepareRepoSteps(ctx, c, policy, mr, srcPlat, tgtPlat); err != nil {
		s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, "", err)
		return err
	}
	s.finishMigrationRun(ctx, run, model.MigrationRunStatusSuccess, "prepared", nil)
	return nil
}

func (s *Service) prepareRepoSteps(ctx context.Context, c *model.MigrationCampaign, policy model.MigrationPolicy, mr *model.MigrationRepo, srcPlat, tgtPlat *model.Platform) error {
	// 1) 源仓预检:存在、未归档、属于源平台。
	srcRepo, err := s.GetRepo(ctx, mr.SourceRepoKey)
	if err != nil {
		return errors.Wrap(err, "load source repo")
	}
	if srcRepo.PlatformID != srcPlat.ID {
		return errors.New("source repo does not belong to campaign source platform")
	}
	srcRemote, err := s.migPlatform.CheckRepo(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo)
	if err != nil {
		return errors.Wrap(err, "source repo preflight failed")
	}
	if srcRemote.Archived {
		return errors.New("source repo is archived")
	}

	// 2) 目标仓:已绑定则校验空仓;未绑定则创建平台仓 + 本地 Repo 记录。
	if mr.TargetRepoKey == "" {
		created, cerr := s.migPlatform.CreateRepo(ctx, tgtPlat, mr.TargetOwner, mr.TargetName)
		if cerr != nil {
			return errors.Wrap(cerr, "create target repo on platform")
		}
		local, lerr := s.CreateRepo(ctx, &model.CreateRepoRequest{
			ProjectID: c.ProjectID, Name: mr.TargetName,
			RemoteURL: created.CloneURL, PlatformID: tgtPlat.ID,
		})
		if lerr != nil {
			return errors.Wrap(lerr, "create target repo record")
		}
		mr.TargetRepoKey = local.Key
		if err := s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
			"target_repo_key": mr.TargetRepoKey, "target_owner": mr.TargetOwner, "target_name": mr.TargetName,
		}); err != nil {
			return err
		}
	}
	tgtRepo, err := s.GetRepo(ctx, mr.TargetRepoKey)
	if err != nil {
		return errors.Wrap(err, "load target repo")
	}
	branches, err := s.migPlatform.ListBranches(ctx, tgtPlat, tgtRepo.PlatformOwner, tgtRepo.PlatformRepo)
	if err != nil {
		return errors.Wrap(err, "list target branches")
	}
	if len(branches) > 0 {
		return fmt.Errorf("target repository %s/%s is not empty (%d branches)", tgtRepo.PlatformOwner, tgtRepo.PlatformRepo, len(branches))
	}

	// 3) 托管 Git 同步任务(幂等:按确定性 key 复用/创建)。
	taskKey := fmt.Sprintf("mig-%d-%d", c.ID, mr.ID)
	task, err := s.GetTask(ctx, taskKey)
	if err != nil {
		if !errors.Is(err, ErrTaskNotFound) {
			return err
		}
		task, err = s.CreateTask(ctx, &model.CreateTaskRequest{
			ProjectID: c.ProjectID, Key: taskKey,
			Name:          "migration:" + c.Key + ":" + mr.SourceRepoKey,
			SourceRepoKey: mr.SourceRepoKey, SourceBranch: "*",
			TargetRepoKey: tgtRepo.Key, TargetBranch: "*",
			SyncMode: "all", Cron: "*/10 * * * *",
			GitTags: true, GitForce: true, Submodules: true, GitPushPrune: true,
			ForcePushPolicy: policy.ForcePushPolicy,
		})
		if err != nil {
			return errors.Wrap(err, "create migration sync task")
		}
	}
	mr.SyncTaskKey = task.Key

	// 4) 源仓 webhook + 触发规则(先接线再跑种子,避免种子期间漏事件)。
	if mr.SourceWebhookID == 0 {
		secret := stringx.UUIDv4()
		wh, werr := s.migPlatform.CreateWebhook(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo,
			policy.CallbackURL, secret, prepareWebhookEvents)
		if werr != nil {
			return errors.Wrap(werr, "create source webhook")
		}
		if serr := s.repos.SetWebhookSecret(mr.SourceRepoKey, secret); serr != nil {
			return errors.Wrap(serr, "persist source webhook secret")
		}
		mr.SourceWebhookID = wh.ID
	}
	ruleName := "migration:" + c.Key
	rules, rerr := s.ListRules(ctx, mr.SourceRepoKey)
	if rerr != nil {
		return errors.Wrap(rerr, "list existing webhook rules")
	}
	hasRule := false
	for _, r := range rules {
		if r.Name == ruleName {
			hasRule = true
			break
		}
	}
	if !hasRule {
		if _, cerr := s.CreateRule(ctx, &model.CreateRuleRequest{
			ProjectID: c.ProjectID, Name: ruleName, RepoKey: mr.SourceRepoKey,
			EventType: "push,branch.*,tag.*", Action: "sync",
			TaskKeys: []string{taskKey}, MinInterval: ptrx.Of(0), Enabled: ptrx.Of(true),
		}); cerr != nil {
			return errors.Wrap(cerr, "create migration webhook rule")
		}
	}

	// 5) Git 种子全量同步(在 phase 切换前完成;失败保持 prepare 可重试)。
	seedRun, err := s.startMigrationRun(ctx, c.ID, mr.ID, model.MigrationRunKindSeedGit, "prepare", "task="+taskKey)
	if err != nil {
		return err
	}
	if err := s.migGit.RunAndWait(ctx, taskKey); err != nil {
		s.finishMigrationRun(ctx, seedRun, model.MigrationRunStatusFailed, "", err)
		return errors.Wrap(err, "seed git sync")
	}
	s.finishMigrationRun(ctx, seedRun, model.MigrationRunStatusSuccess, "seeded", nil)

	// 6) 持久化仓库对状态并进入 dual_write。
	if err := s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
		"state": model.MigrationPhaseDualWrite, "sync_task_key": mr.SyncTaskKey,
		"source_webhook_id": mr.SourceWebhookID, "seed_strategy_used": policy.SeedStrategy,
		"last_error": "",
	}); err != nil {
		return err
	}
	mr.State = model.MigrationPhaseDualWrite
	return nil
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestPrepareMigration' -count=1`
Expected: PASS

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add service/migration_prepare.go service/migration_service_test.go
git commit -m "feat: migration prepare seeds git and wires source webhook"
```

---

### Task 7: core Service verify（Git Parity）与 cutover/rollback

**Files:**
- Create: `service/migration_verify.go`
- Test: `service/migration_service_test.go`（追加）

**Interfaces:**
- Consumes: Task 5/6 的 Service 字段、接口、`setCampaignPhase`、`startMigrationRun`/`finishMigrationRun`、`migrationPlatform.CollectRefs/ArchiveRepo/UnarchiveRepo/DeleteWebhook`、`migGit.RunAndWait/Disable`。
- Produces:
  - `(s *Service) VerifyMigration(ctx, campaignID uint) (*migration.ParityReport, error)`
  - `(s *Service) CutoverMigration(ctx, campaignID uint) (*migration.CutoverReport, error)`
  - `(s *Service) RollbackMigration(ctx, campaignID uint, reason string) error`
  - `(s *Service) GetMigrationParity(ctx, repoID uint) (*migration.ParityReport, error)`（读 `MigrationRepo.Parity`）

- [ ] **Step 1: 写失败测试** — 追加到 `service/migration_service_test.go`

```go
func setupReadyForVerify(t *testing.T) (*Service, *fakeMigrationPlatform, *fakeMigrationGitSyncer, *model.MigrationCampaign) {
	t.Helper()
	svc, fp, fg := newMigrationTestService(t)
	ctx := context.Background()
	src, tgt, _ := seedMigrationPlatforms(t, svc)
	fp.repoByPath["src-group/app"] = &sdkmodel.PlatformRepo{
		Owner: "src-group", Name: "app", CloneURL: "https://old.gitlab.example/src-group/app.git", DefaultBranch: "main",
	}
	fp.created = &sdkmodel.PlatformRepo{
		Owner: "dst-group", Name: "app", CloneURL: "https://new.gitlab.example/dst-group/app.git", DefaultBranch: "main",
	}
	fp.branchesByPath["dst-group/app"] = nil
	refs := migration.RefSnapshot{
		DefaultBranch: "main",
		Branches:      map[string]string{"main": "aaa", "dev": "bbb"},
		Tags:          map[string]string{"v1.0.0": "ccc"},
	}
	fp.refsByPath["src-group/app"] = refs
	fp.refsByPath["dst-group/app"] = refs
	c := createMigrationCampaignWithRepo(t, svc, src.ID, tgt.ID)
	rep, err := svc.PrepareMigration(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, rep.Passed)
	return svc, fp, fg, c
}

func TestVerifyAndCutoverMigration_Success(t *testing.T) {
	svc, fp, fg, c := setupReadyForVerify(t)
	ctx := context.Background()

	parity, err := svc.VerifyMigration(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, parity.Passed, "blocking: %v", parity.Blocking)

	got, _ := svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhaseVerifying, got.Phase)

	cut, err := svc.CutoverMigration(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, cut.Completed, "cutover report: %+v", cut)
	require.Equal(t, []string{"src-group/app"}, fp.archived)
	require.Equal(t, []int64{77}, fp.deletedWebhooks)
	require.Len(t, fg.ran, 2, "seed + final sync")
	require.Len(t, fg.disabled, 1)

	got, _ = svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhaseCompleted, got.Phase)
	mrs, _ := svc.migrationRepos.ListByCampaign(ctx, c.ID)
	require.Len(t, mrs, 1)
	require.Equal(t, model.MigrationPhaseCompleted, mrs[0].State)
	require.True(t, mrs[0].TargetWritable)
	require.NotNil(t, mrs[0].SourceFrozenAt)
}

func TestVerifyMigration_FailsOnDivergentRefs(t *testing.T) {
	svc, fp, _, c := setupReadyForVerify(t)
	ctx := context.Background()
	fp.refsByPath["dst-group/app"] = migration.RefSnapshot{
		DefaultBranch: "main",
		Branches:      map[string]string{"main": "different"},
		Tags:          map[string]string{},
	}
	parity, err := svc.VerifyMigration(ctx, c.ID)
	require.NoError(t, err)
	require.False(t, parity.Passed)
	require.NotEmpty(t, parity.Blocking)
	got, _ := svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhaseDualWrite, got.Phase)
}

func TestCutoverMigration_RollsBackWhenFinalParityFails(t *testing.T) {
	svc, fp, _, c := setupReadyForVerify(t)
	ctx := context.Background()
	parity, err := svc.VerifyMigration(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, parity.Passed)

	// verifying 通过后目标侧发生漂移:冻结后的最终门禁必须抓到并回滚。
	fp.refsByPath["dst-group/app"] = migration.RefSnapshot{
		DefaultBranch: "main",
		Branches:      map[string]string{"main": "aaa"},
		Tags:          map[string]string{"v1.0.0": "ccc"},
	}
	cut, err := svc.CutoverMigration(ctx, c.ID)
	require.NoError(t, err)
	require.False(t, cut.Completed)
	require.Equal(t, []string{"src-group/app"}, fp.archived)
	require.Equal(t, []string{"src-group/app"}, fp.unarchived, "source must be unarchived on rollback")
	require.Empty(t, fp.deletedWebhooks, "webhook must remain for resumed dual-write")

	got, _ := svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhaseDualWrite, got.Phase)
	mrs, _ := svc.migrationRepos.ListByCampaign(ctx, c.ID)
	require.Len(t, mrs, 1)
	require.False(t, mrs[0].TargetWritable)
	require.Nil(t, mrs[0].SourceFrozenAt)
}

func TestCutoverMigration_AbortsWhenArchiveFails(t *testing.T) {
	svc, fp, fg, c := setupReadyForVerify(t)
	ctx := context.Background()
	_, err := svc.VerifyMigration(ctx, c.ID)
	require.NoError(t, err)
	fp.archiveErr = errors.New("archive denied")
	beforeRuns := len(fg.ran)

	cut, err := svc.CutoverMigration(ctx, c.ID)
	require.NoError(t, err)
	require.False(t, cut.Completed)
	require.Empty(t, fp.unarchived, "nothing archived, nothing to unarchive")
	require.Len(t, fg.ran, beforeRuns, "final sync must not run when freeze fails")
	got, _ := svc.GetMigrationCampaign(ctx, c.ID)
	require.Equal(t, model.MigrationPhaseVerifying, got.Phase, "archive failure leaves source untouched so campaign stays verifying")
}
```

（测试文件需补 `"github.com/oekit/pkg/errors"` 与 `migration` 导入。）

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestVerifyAndCutover|TestVerifyMigration|TestCutoverMigration' -count=1`
Expected: FAIL（`VerifyMigration` / `CutoverMigration` 未定义）

- [ ] **Step 3: 实现 verify / cutover / rollback**

`service/migration_verify.go`：

```go
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/git-ferry-core/migration"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
)

// VerifyMigration 执行 Git refs Parity;全部通过则活动进入 verifying,否则回到/保持 dual_write。
func (s *Service) VerifyMigration(ctx context.Context, campaignID uint) (*migration.ParityReport, error) {
	c, err := s.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if c.Phase != model.MigrationPhaseDualWrite && c.Phase != model.MigrationPhaseVerifying {
		return nil, fmt.Errorf("verify requires phase=dual_write or verifying (got %s)", c.Phase)
	}
	policy, err := model.ParseMigrationPolicy(c.Policy)
	if err != nil {
		return nil, err
	}
	if len(policy.MetadataTypes) != 0 {
		return nil, ErrMigrationMetadataUnsupported
	}
	repos, err := s.migrationRepos.ListByCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	run, err := s.startMigrationRun(ctx, c.ID, 0, model.MigrationRunKindVerify, "api", "")
	if err != nil {
		return nil, err
	}

	perRepo := make([]*migration.ParityReport, 0, len(repos))
	for _, mr := range repos {
		rep, verr := s.verifyRepoRefs(ctx, c, mr)
		if verr != nil {
			rep = migration.BuildParityReport([]migration.Check{{
				Category: "refs", Key: mr.SourceRepoKey, Status: migration.CheckFail, Detail: verr.Error(),
			}})
		}
		perRepo = append(perRepo, rep)
		if raw, merr := json.Marshal(rep); merr == nil {
			now := time.Now()
			_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
				"parity": string(raw), "parity_checked_at": &now,
			})
		}
		nextState := model.MigrationPhaseVerifying
		if !rep.Passed {
			nextState = model.MigrationPhaseDualWrite
		}
		if mr.State != nextState {
			_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{"state": nextState})
		}
	}
	combined := migration.MergeParityReports(perRepo...)
	if raw, merr := json.Marshal(combined); merr == nil {
		if combined.Passed {
			if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseVerifying); err != nil {
				s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, string(raw), err)
				return nil, err
			}
		} else if c.Phase == model.MigrationPhaseVerifying {
			if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseDualWrite); err != nil {
				s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, string(raw), err)
				return nil, err
			}
		}
		summary := string(raw)
		if combined.Passed {
			s.finishMigrationRun(ctx, run, model.MigrationRunStatusSuccess, summary, nil)
		} else {
			s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, summary, errors.New("parity gate failed"))
		}
	}
	return combined, nil
}

func (s *Service) verifyRepoRefs(ctx context.Context, c *model.MigrationCampaign, mr *model.MigrationRepo) (*migration.ParityReport, error) {
	if mr.TargetRepoKey == "" {
		return nil, errors.New("target repo is not bound")
	}
	srcRepo, err := s.GetRepo(ctx, mr.SourceRepoKey)
	if err != nil {
		return nil, errors.Wrap(err, "load source repo")
	}
	tgtRepo, err := s.GetRepo(ctx, mr.TargetRepoKey)
	if err != nil {
		return nil, errors.Wrap(err, "load target repo")
	}
	srcPlat, err := s.GetPlatformByID(ctx, c.SourcePlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load source platform")
	}
	tgtPlat, err := s.GetPlatformByID(ctx, c.TargetPlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load target platform")
	}
	srcRefs, err := s.migPlatform.CollectRefs(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo)
	if err != nil {
		return nil, errors.Wrap(err, "collect source refs")
	}
	tgtRefs, err := s.migPlatform.CollectRefs(ctx, tgtPlat, tgtRepo.PlatformOwner, tgtRepo.PlatformRepo)
	if err != nil {
		return nil, errors.Wrap(err, "collect target refs")
	}
	checks := migration.CompareRefs(srcRefs, tgtRefs)
	for i := range checks {
		checks[i].Key = mr.SourceRepoKey + ":" + checks[i].Key
	}
	return migration.BuildParityReport(checks), nil
}

// GetMigrationParity 读取仓库对最近一次 Parity 报告。
func (s *Service) GetMigrationParity(ctx context.Context, repoID uint) (*migration.ParityReport, error) {
	mr, err := s.migrationRepos.Get(ctx, repoID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrMigrationNotFound
		}
		return nil, err
	}
	if mr.Parity == "" {
		return nil, errors.New("no parity report recorded yet")
	}
	var rep migration.ParityReport
	if err := json.Unmarshal([]byte(mr.Parity), &rep); err != nil {
		return nil, errors.Wrap(err, "decode parity report")
	}
	return &rep, nil
}

// CutoverMigration 冻结源仓 → 最终追平 → 最终门禁 → 启用目标 → 收尾禁用任务/删 webhook。
// 冻结后的任一失败自动回滚(解冻源仓、恢复双写、目标保持只读)。
func (s *Service) CutoverMigration(ctx context.Context, campaignID uint) (*migration.CutoverReport, error) {
	c, err := s.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if c.Phase != model.MigrationPhaseVerifying {
		return nil, fmt.Errorf("cutover requires phase=verifying (got %s)", c.Phase)
	}
	policy, err := model.ParseMigrationPolicy(c.Policy)
	if err != nil {
		return nil, err
	}
	if len(policy.MetadataTypes) != 0 {
		return nil, ErrMigrationMetadataUnsupported
	}
	repos, err := s.migrationRepos.ListByCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	run, err := s.startMigrationRun(ctx, c.ID, 0, model.MigrationRunKindCutover, "api", "")
	if err != nil {
		return nil, err
	}
	srcPlat, err := s.GetPlatformByID(ctx, c.SourcePlatformID)
	if err != nil {
		return nil, errors.Wrap(err, "load source platform")
	}
	report := &migration.CutoverReport{CampaignID: c.ID}
	var frozen []cutoverFrozenRepo

	rollback := func(cause error) (*migration.CutoverReport, error) {
		rbErr := s.rollbackFrozen(ctx, c, frozen)
		s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, "", cause)
		if rbErr != nil {
			_ = s.migrationCampaigns.UpdateFields(ctx, c.ID, map[string]any{"phase": model.MigrationPhaseFailed})
			c.Phase = model.MigrationPhaseFailed
			return report, errors.Wrap(rbErr, "cutover failed and rollback failed")
		}
		if c.Phase == model.MigrationPhaseCutover {
			if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseDualWrite); err != nil {
				return report, err
			}
		}
		for _, mr := range repos {
			if mr.State != model.MigrationPhaseCompleted {
				_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{"state": model.MigrationPhaseDualWrite})
			}
		}
		return report, nil
	}

	// 先进入 cutover 阶段(允许 cutover -> dual_write/verifying 回滚转换)。
	if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseCutover); err != nil {
		s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, "", err)
		return nil, err
	}

	for _, mr := range repos {
		rr := migration.CutoverRepoReport{RepoID: mr.ID, SourceRepoKey: mr.SourceRepoKey, TargetRepoKey: mr.TargetRepoKey}
		if mr.State != model.MigrationPhaseVerifying {
			rr.Error = fmt.Sprintf("repo state is %s, require verifying", mr.State)
			report.Repos = append(report.Repos, rr)
			return rollback(errors.New(rr.Error))
		}
		srcRepo, rerr := s.GetRepo(ctx, mr.SourceRepoKey)
		if rerr != nil {
			rr.Error = rerr.Error()
			report.Repos = append(report.Repos, rr)
			return rollback(rerr)
		}
		// 1) 冻结源仓
		if aerr := s.migPlatform.ArchiveRepo(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo); aerr != nil {
			// 归档失败:源仓未被改动,无需回滚(保持 verifying 可重试)。
			rr.Error = "archive source: " + aerr.Error()
			report.Repos = append(report.Repos, rr)
			s.finishMigrationRun(ctx, run, model.MigrationRunStatusFailed, "", aerr)
			_ = s.setCampaignPhase(ctx, c, model.MigrationPhaseVerifying)
			return report, nil
		}
		now := time.Now()
		_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{"source_frozen_at": &now})
		mr.SourceFrozenAt = &now
		rr.Frozen = true
		frozen = append(frozen, cutoverFrozenRepo{mr: mr, src: srcRepo, plat: srcPlat})

		// 2) 排空 + 最终追平
		if serr := s.migGit.RunAndWait(ctx, mr.SyncTaskKey); serr != nil {
			rr.Error = "final sync: " + serr.Error()
			report.Repos = append(report.Repos, rr)
			return rollback(serr)
		}

		// 3) 最终门禁(冻结后重跑,不复用 verifying 的旧报告)
		parity, verr := s.verifyRepoRefs(ctx, c, mr)
		if verr != nil {
			rr.Error = "final parity: " + verr.Error()
			report.Repos = append(report.Repos, rr)
			return rollback(verr)
		}
		rr.Parity = parity
		if raw, merr := json.Marshal(parity); merr == nil {
			checked := time.Now()
			_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
				"parity": string(raw), "parity_checked_at": &checked,
			})
		}
		if !parity.Passed {
			rr.Error = "final parity gate failed"
			report.Repos = append(report.Repos, rr)
			return rollback(errors.New("final parity gate failed"))
		}

		// 4) 启用目标(M1 仅置状态;成员角色恢复在 M2/M3)
		_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{"target_writable": true})
		rr.TargetWritable = true
		report.Repos = append(report.Repos, rr)
	}

	// 5) 收尾:删源仓迁移 webhook、禁用托管任务、仓库对/活动 completed。
	cleanupFailures := []string{}
	for _, mr := range repos {
		if mr.SourceWebhookID != 0 {
			srcRepo, rerr := s.GetRepo(ctx, mr.SourceRepoKey)
			if rerr != nil {
				cleanupFailures = append(cleanupFailures, "load source repo: "+rerr.Error())
			} else if derr := s.migPlatform.DeleteWebhook(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo, mr.SourceWebhookID); derr != nil {
				cleanupFailures = append(cleanupFailures, "delete webhook: "+derr.Error())
			}
		}
		if mr.SyncTaskKey != "" {
			if derr := s.migGit.Disable(ctx, mr.SyncTaskKey); derr != nil {
				cleanupFailures = append(cleanupFailures, "disable task: "+derr.Error())
			}
		}
		_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{"state": model.MigrationPhaseCompleted})
	}
	report.Completed = true
	summary := ""
	if raw, merr := json.Marshal(report); merr == nil {
		summary = string(raw)
	}
	if len(cleanupFailures) > 0 {
		s.finishMigrationRun(ctx, run, model.MigrationRunStatusSuccess,
			summary+"\ncleanup_warnings="+fmt.Sprintf("%v", cleanupFailures), nil)
	} else {
		s.finishMigrationRun(ctx, run, model.MigrationRunStatusSuccess, summary, nil)
	}
	if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseCompleted); err != nil {
		return report, err
	}
	return report, nil
}

// cutoverFrozenRepo 记录本次 cutover 已冻结的源仓,供失败回滚解冻。
type cutoverFrozenRepo struct {
	mr   *model.MigrationRepo
	src  *model.Repo
	plat *model.Platform
}

// rollbackFrozen 解冻本次 cutover 已冻结的源仓,并恢复仓库对状态为 dual_write。
func (s *Service) rollbackFrozen(ctx context.Context, _ *model.MigrationCampaign, frozen []cutoverFrozenRepo) error {
	if len(frozen) == 0 {
		return nil
	}
	var firstErr error
	for _, f := range frozen {
		if err := s.migPlatform.UnarchiveRepo(ctx, f.plat, f.src.PlatformOwner, f.src.PlatformRepo); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		_ = s.migrationRepos.UpdateFields(ctx, f.mr.ID, map[string]any{
			"source_frozen_at": nil, "state": model.MigrationPhaseDualWrite, "last_error": "",
		})
	}
	return firstErr
}
```

`RollbackMigration`（人工中止）：

```go
// RollbackMigration 人工中止活动:若有冻结源仓先解冻,停止托管任务,活动标 rolled_back。
func (s *Service) RollbackMigration(ctx context.Context, campaignID uint, reason string) error {
	c, err := s.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		return err
	}
	if c.Phase == model.MigrationPhaseCompleted || c.Phase == model.MigrationPhaseRolledBack {
		return fmt.Errorf("cannot rollback campaign in terminal phase %s", c.Phase)
	}
	srcPlat, err := s.GetPlatformByID(ctx, c.SourcePlatformID)
	if err != nil {
		return err
	}
	repos, err := s.migrationRepos.ListByCampaign(ctx, campaignID)
	if err != nil {
		return err
	}
	for _, mr := range repos {
		if mr.SourceFrozenAt != nil {
			srcRepo, rerr := s.GetRepo(ctx, mr.SourceRepoKey)
			if rerr == nil {
				if uerr := s.migPlatform.UnarchiveRepo(ctx, srcPlat, srcRepo.PlatformOwner, srcRepo.PlatformRepo); uerr != nil {
					_ = s.setCampaignPhase(ctx, c, model.MigrationPhaseFailed)
					return errors.Wrap(uerr, "unarchive source during rollback")
				}
			}
		}
		if mr.SyncTaskKey != "" {
			_ = s.migGit.Disable(ctx, mr.SyncTaskKey)
		}
		_ = s.migrationRepos.UpdateFields(ctx, mr.ID, map[string]any{
			"source_frozen_at": nil, "state": model.MigrationPhaseRolledBack, "last_error": reason,
		})
	}
	if err := s.setCampaignPhase(ctx, c, model.MigrationPhaseRolledBack); err != nil {
		return err
	}
	_, _ = s.startMigrationRun(ctx, c.ID, 0, model.MigrationRunKindRollback, "api", "reason="+reason)
	return nil
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./service -run 'TestVerifyAndCutover|TestVerifyMigration|TestCutoverMigration|TestPrepareMigration' -count=1`
Expected: PASS
再跑全包: `go test ./migration ./model ./repository ./service -count=1`
Expected: PASS

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add service/migration_verify.go service/migration_service_test.go
git commit -m "feat: migration verify parity, cutover with freeze/rollback"
```

---

### Task 8: 壳层 API（handlers + 路由 + IDL/OpenAPI）

**Files:**
- Create: `idl/migration.thrift`
- Create: `biz/handler/git_sync/migration.go`
- Modify: `biz/router/custom.go`
- Regenerate: `docs/openapi.json`, `internal/pkg/swagger/openapi.json`

**Interfaces:**
- Consumes: Task 5/6/7 的 Service 方法（`*corebridge.Service` 是 core `Service` 的别名，方法直接可用；DTO 用本地 struct + `corebridge` 模型别名，常量/策略类型可在 `internal/corebridge/corebridge.go` 增加 `type ( MigrationCampaign = model.MigrationCampaign; MigrationRepo = model.MigrationRepo; MigrationPolicy = model.MigrationPolicy )`）。
- Produces:
  - `GET /api/v1/migrations` → `ListMigrations`
  - `GET /api/v1/migration?id=` → `GetMigration`
  - `POST /api/v1/migration/create` → `CreateMigration`
  - `POST /api/v1/migration/update` → `UpdateMigration`
  - `POST /api/v1/migration/repo/add` → `AddMigrationRepo`
  - `POST /api/v1/migration/prepare` → `PrepareMigration`
  - `POST /api/v1/migration/verify` → `VerifyMigration`
  - `POST /api/v1/migration/cutover` → `CutoverMigration`
  - `POST /api/v1/migration/rollback` → `RollbackMigration`
  - `GET /api/v1/migration/runs?campaign_id=&repo_id=&offset=&limit=` → `ListMigrationRuns`
  - `GET /api/v1/migration/parity?repo_id=` → `GetMigrationParity`

- [ ] **Step 1: 写契约（先让契约测试失败）** — `idl/migration.thrift`

```thrift
// 仓库搬迁双写 M1 IDL:DTO 仅用于 OpenAPI 契约(handler 走 custom router 手写绑定,
// 与 projects 同模式)。路径必须与 biz/router/custom.go 注册一致(contract gate 双向校验)。

struct MigrationCampaignInfo {
    1: i64 id (api.json="id")
    2: i64 projectId (api.json="project_id")
    3: string key (api.json="key")
    4: string name (api.json="name")
    5: string description (api.json="description")
    6: i64 sourcePlatformId (api.json="source_platform_id")
    7: i64 targetPlatformId (api.json="target_platform_id")
    8: string phase (api.json="phase")
    9: string policy (api.json="policy")
    10: string createdAt (api.json="created_at")
}

struct ListMigrationsReq {
    1: optional i64 projectId (api.query="project_id")
    2: optional i32 offset (api.query="offset")
    3: optional i32 limit (api.query="limit")
}

struct ListMigrationsResp {
    1: list<MigrationCampaignInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct GetMigrationReq {
    1: i64 id (api.query="id")
}

struct GetMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct CreateMigrationReq {
    1: optional i64 projectId (api.json="project_id")
    2: string name (api.json="name")
    3: string description (api.json="description")
    4: i64 sourcePlatformId (api.json="source_platform_id")
    5: i64 targetPlatformId (api.json="target_platform_id")
    6: list<string> metadataTypes (api.json="metadata_types")
    7: string seedStrategy (api.json="seed_strategy")
    8: string callbackUrl (api.json="callback_url")
}

struct CreateMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct UpdateMigrationReq {
    1: i64 id (api.json="id")
    2: string name (api.json="name")
    3: string description (api.json="description")
}

struct UpdateMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct AddMigrationRepoReq {
    1: i64 campaignId (api.json="campaign_id")
    2: string sourceRepoKey (api.json="source_repo_key")
    3: string targetOwner (api.json="target_owner")
    4: string targetName (api.json="target_name")
}

struct AddMigrationRepoResp {
    1: i64 id (api.json="id")
    2: string state (api.json="state")
    3: string targetRepoKey (api.json="target_repo_key")
}

struct PrepareMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct PrepareMigrationResp {
    1: bool passed (api.json="passed")
}

struct VerifyMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct VerifyMigrationResp {
    1: bool passed (api.json="passed")
}

struct CutoverMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct CutoverMigrationResp {
    1: bool completed (api.json="completed")
}

struct RollbackMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
    2: string reason (api.json="reason")
}

struct RollbackMigrationResp {
    1: bool success (api.json="success")
}

struct ListMigrationRunsReq {
    1: i64 campaignId (api.query="campaign_id")
    2: optional i64 repoId (api.query="repo_id")
    3: optional i32 offset (api.query="offset")
    4: optional i32 limit (api.query="limit")
}

struct MigrationRunInfo {
    1: i64 id (api.json="id")
    2: i64 campaignId (api.json="campaign_id")
    3: i64 repoId (api.json="repo_id")
    4: string kind (api.json="kind")
    5: string trigger (api.json="trigger")
    6: string status (api.json="status")
    7: string summary (api.json="summary")
    8: string error (api.json="error")
    9: i64 durationMs (api.json="duration_ms")
    10: string createdAt (api.json="created_at")
}

struct ListMigrationRunsResp {
    1: list<MigrationRunInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct GetMigrationParityReq {
    1: i64 repoId (api.query="repo_id")
}

struct GetMigrationParityResp {
    1: bool passed (api.json="passed")
}

service MigrationService {
    ListMigrationsResp ListMigrations(1: ListMigrationsReq req) (api.get="/api/v1/migrations")
    GetMigrationResp GetMigration(1: GetMigrationReq req) (api.get="/api/v1/migration")
    CreateMigrationResp CreateMigration(1: CreateMigrationReq req) (api.post="/api/v1/migration/create")
    UpdateMigrationResp UpdateMigration(1: UpdateMigrationReq req) (api.post="/api/v1/migration/update")
    AddMigrationRepoResp AddMigrationRepo(1: AddMigrationRepoReq req) (api.post="/api/v1/migration/repo/add")
    PrepareMigrationResp PrepareMigration(1: PrepareMigrationReq req) (api.post="/api/v1/migration/prepare")
    VerifyMigrationResp VerifyMigration(1: VerifyMigrationReq req) (api.post="/api/v1/migration/verify")
    CutoverMigrationResp CutoverMigration(1: CutoverMigrationReq req) (api.post="/api/v1/migration/cutover")
    RollbackMigrationResp RollbackMigration(1: RollbackMigrationReq req) (api.post="/api/v1/migration/rollback")
    ListMigrationRunsResp ListMigrationRuns(1: ListMigrationRunsReq req) (api.get="/api/v1/migration/runs")
    GetMigrationParityResp GetMigrationParity(1: GetMigrationParityReq req) (api.get="/api/v1/migration/parity")
}
```

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry && go test ./internal/pkg/swagger -run TestOpenAPI -count=1`
Expected: FAIL（OpenAPI 缺 `/api/v1/migration*` 与 `/api/v1/migrations`）

- [ ] **Step 2: 写 handlers** — `biz/handler/git_sync/migration.go`

```go
package git_sync

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

type createMigrationReq struct {
	ProjectID        uint     `json:"project_id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	SourcePlatformID uint     `json:"source_platform_id"`
	TargetPlatformID uint     `json:"target_platform_id"`
	MetadataTypes    []string `json:"metadata_types"`
	SeedStrategy     string   `json:"seed_strategy"`
	CallbackURL      string   `json:"callback_url"`
}

// ListMigrations GET /api/v1/migrations
func ListMigrations(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	projectID := migrationQueryUint(c, "project_id")
	offset := migrationQueryInt(c, "offset")
	limit := migrationQueryInt(c, "limit")
	list, total, err := svc.ListMigrationCampaigns(ctx, projectID, offset, limit)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": list, "total": total})
}

// GetMigration GET /api/v1/migration?id=
func GetMigration(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	id := migrationQueryUint(c, "id")
	if id == 0 {
		response.BadRequest(c, "id is required")
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, id)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionRead, camp.ProjectID, "migration", camp.Key) {
		return
	}
	response.Success(c, map[string]any{"campaign": camp})
}

// CreateMigration POST /api/v1/migration/create
func CreateMigration(ctx context.Context, c *app.RequestContext) {
	var req createMigrationReq
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if req.Name == "" || req.SourcePlatformID == 0 || req.TargetPlatformID == 0 {
		response.BadRequest(c, "name, source_platform_id, target_platform_id are required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	projectID, ok := ensureProject(ctx, c, req.ProjectID)
	if !ok {
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, projectID, "migration", req.Name) {
		return
	}
	camp, err := svc.CreateMigrationCampaign(ctx, &model.CreateMigrationCampaignRequest{
		ProjectID: projectID, Name: req.Name, Description: req.Description,
		SourcePlatformID: req.SourcePlatformID, TargetPlatformID: req.TargetPlatformID,
		MetadataTypes: req.MetadataTypes, SeedStrategy: req.SeedStrategy, CallbackURL: req.CallbackURL,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "create", "migration", camp.Key, "创建搬迁活动 "+camp.Name, "")
	response.Created(c, map[string]any{"campaign": camp})
}

// UpdateMigration POST /api/v1/migration/update
func UpdateMigration(ctx context.Context, c *app.RequestContext) {
	var req struct {
		ID          uint   `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.BindAndValidate(&req); err != nil || req.ID == 0 {
		response.BadRequest(c, "id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	updated, err := svc.UpdateMigrationCampaign(ctx, req.ID, &model.UpdateMigrationCampaignRequest{Name: req.Name, Description: req.Description})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "update", "migration", updated.Key, "更新搬迁活动 "+updated.Key, "")
	response.Success(c, map[string]any{"campaign": updated})
}

// AddMigrationRepo POST /api/v1/migration/repo/add
func AddMigrationRepo(ctx context.Context, c *app.RequestContext) {
	var req struct {
		CampaignID    uint   `json:"campaign_id"`
		SourceRepoKey string `json:"source_repo_key"`
		TargetOwner   string `json:"target_owner"`
		TargetName    string `json:"target_name"`
	}
	if err := c.BindAndValidate(&req); err != nil || req.CampaignID == 0 || req.SourceRepoKey == "" {
		response.BadRequest(c, "campaign_id and source_repo_key are required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	mr, err := svc.AddMigrationRepo(ctx, req.CampaignID, &model.AddMigrationRepoRequest{
		SourceRepoKey: req.SourceRepoKey, TargetOwner: req.TargetOwner, TargetName: req.TargetName,
	})
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "repo_add", "migration", camp.Key, "添加搬迁仓库对 "+mr.SourceRepoKey, "")
	response.Success(c, map[string]any{"id": mr.ID, "state": mr.State, "target_repo_key": mr.TargetRepoKey})
}

// PrepareMigration POST /api/v1/migration/prepare
func PrepareMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.PrepareMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "prepare", "migration", camp.Key, "执行搬迁 preflight+种子", "")
	response.Success(c, rep)
}

// VerifyMigration POST /api/v1/migration/verify
func VerifyMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.VerifyMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, rep)
}

// CutoverMigration POST /api/v1/migration/cutover
func CutoverMigration(ctx context.Context, c *app.RequestContext) {
	svc, camp, ok := migrationActionCampaign(ctx, c)
	if !ok {
		return
	}
	rep, err := svc.CutoverMigration(ctx, camp.ID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "cutover", "migration", camp.Key, "执行搬迁切换", "")
	response.Success(c, rep)
}

// RollbackMigration POST /api/v1/migration/rollback
func RollbackMigration(ctx context.Context, c *app.RequestContext) {
	var req struct {
		CampaignID uint   `json:"campaign_id"`
		Reason     string `json:"reason"`
	}
	if err := c.BindAndValidate(&req); err != nil || req.CampaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return
	}
	if err := svc.RollbackMigration(ctx, req.CampaignID, req.Reason); err != nil {
		response.FromError(c, err)
		return
	}
	recordAuditDetail(ctx, c, "rollback", "migration", camp.Key, "回滚搬迁活动: "+req.Reason, "")
	response.Success(c, map[string]any{"success": true})
}

// ListMigrationRuns GET /api/v1/migration/runs?campaign_id=&repo_id=&offset=&limit=
func ListMigrationRuns(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	campaignID := migrationQueryUint(c, "campaign_id")
	if campaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return
	}
	camp, err := svc.GetMigrationCampaign(ctx, campaignID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	if !RequireProject(ctx, c, authz.ActionRead, camp.ProjectID, "migration", camp.Key) {
		return
	}
	runs, total, err := svc.ListMigrationRuns(ctx, campaignID,
		migrationQueryUint(c, "repo_id"), migrationQueryInt(c, "offset"), migrationQueryInt(c, "limit"))
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, map[string]any{"list": runs, "total": total})
}

// GetMigrationParity GET /api/v1/migration/parity?repo_id=
func GetMigrationParity(ctx context.Context, c *app.RequestContext) {
	svc, ok := requireSyncService(c)
	if !ok {
		return
	}
	repoID := migrationQueryUint(c, "repo_id")
	if repoID == 0 {
		response.BadRequest(c, "repo_id is required")
		return
	}
	rep, err := svc.GetMigrationParity(ctx, repoID)
	if err != nil {
		response.FromError(c, err)
		return
	}
	response.Success(c, rep)
}

// migrationActionCampaign 解析 POST body 的 campaign_id 并做项目写权限校验。
func migrationActionCampaign(ctx context.Context, c *app.RequestContext) (*corebridge.Service, *corebridge.MigrationCampaign, bool) {
	var req struct {
		CampaignID uint `json:"campaign_id"`
	}
	if err := c.BindAndValidate(&req); err != nil || req.CampaignID == 0 {
		response.BadRequest(c, "campaign_id is required")
		return nil, nil, false
	}
	svc, ok := requireSyncService(c)
	if !ok {
		return nil, nil, false
	}
	camp, err := svc.GetMigrationCampaign(ctx, req.CampaignID)
	if err != nil {
		response.FromError(c, err)
		return nil, nil, false
	}
	if !RequireProject(ctx, c, authz.ActionWrite, camp.ProjectID, "migration", camp.Key) {
		return nil, nil, false
	}
	return svc, camp, true
}
```

文件内补充两个 query helper（用仓内既有 `c.Query(...)` + `convert.Str2Int` 口径，避免与其它文件重名）：

```go
func migrationQueryUint(c *app.RequestContext, key string) uint {
	return uint(convert.Str2Int(c.Query(key), 0))
}

func migrationQueryInt(c *app.RequestContext, key string) int {
	return convert.Str2Int(c.Query(key), 0)
}
```

并在 `internal/corebridge/corebridge.go` 增加：

```go
type (
	MigrationCampaign = model.MigrationCampaign
	MigrationRepo     = model.MigrationRepo
	MigrationPolicy   = model.MigrationPolicy
)
```

- [ ] **Step 3: 注册路由** — `biz/router/custom.go`

在 `projectsAPI` 组附近新增（沿用同一组中间件）：

```go
	// ===== 仓库搬迁双写 M1：活动/仓库对/阶段动作 =====
	migrationAPI := r.Group("/api/v1",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	migrationAPI.GET("/migrations", git_sync.ListMigrations)
	migrationAPI.GET("/migration", git_sync.GetMigration)
	migrationAPI.POST("/migration/create", git_sync.WriteGuard(), git_sync.CreateMigration)
	migrationAPI.POST("/migration/update", git_sync.WriteGuard(), git_sync.UpdateMigration)
	migrationAPI.POST("/migration/repo/add", git_sync.WriteGuard(), git_sync.AddMigrationRepo)
	migrationAPI.POST("/migration/prepare", git_sync.WriteGuard(), git_sync.PrepareMigration)
	migrationAPI.POST("/migration/verify", git_sync.WriteGuard(), git_sync.VerifyMigration)
	migrationAPI.POST("/migration/cutover", git_sync.WriteGuard(), git_sync.CutoverMigration)
	migrationAPI.POST("/migration/rollback", git_sync.WriteGuard(), git_sync.RollbackMigration)
	migrationAPI.GET("/migration/runs", git_sync.ListMigrationRuns)
	migrationAPI.GET("/migration/parity", git_sync.GetMigrationParity)
```

- [ ] **Step 4: 生成 OpenAPI 并跑契约测试**

Run: `cd /Users/zhangyi/my_project/gitlib-hub/git-ferry && make apidoc`
Expected: 更新 `docs/openapi.json` 与 `internal/pkg/swagger/openapi.json`（生成物包含 `/api/v1/migrations` 与 `/api/v1/migration*`）
Run: `go test ./internal/pkg/swagger -run 'TestOpenAPI|TestContract' -count=1`
Expected: PASS
Run: `go build ./... && go vet ./biz/handler/git_sync ./biz/router`
Expected: PASS（query 读取沿用仓内 `c.Query(...)` 口径，若 Hertz 版本差异导致编译错误按失败信息调整 helper 实现，不改路由与响应结构）

- [ ] **Step 5: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry
printf '%s\n' 'feat: 仓库搬迁双写 M1 API（活动/仓库对/prepare/verify/cutover/rollback）' > /tmp/migration-api-msg.txt
scripts/release-commit.sh /tmp/migration-api-msg.txt \
  idl/migration.thrift biz/handler/git_sync/migration.go biz/router/custom.go internal/corebridge/corebridge.go \
  docs/openapi.json internal/pkg/swagger/openapi.json
```

---

### Task 9: 跨仓版本对齐、文档与 M1 验收

**Files:**
- Modify: `git-ferry-core/go.mod`（`github.com/yi-nology/go-git-platform` → `v1.17.0`）
- Modify: `git-ferry/go.mod`（SDK `v1.17.0`、core `v0.84.0`）
- Modify: `git-ferry-core/CHANGELOG.md`, `git-ferry/CHANGELOG.md`, `go-git-platform/CHANGELOG.md`
- Modify: `git-ferry/docs/design/migration-dual-write-design.md` 状态行（`设计已确认，待实施` → `M1 实施中/已实现`，按实际更新）

**Interfaces:**
- Consumes: Task 1–8 的实现与测试。
- Produces: 可发布的三仓版本对齐（版本号：SDK `v1.17.0`、core `v0.84.0`、壳 `v3.36.0`；若执行时已有更高版本则顺延到下一个 minor，不覆盖已发布 tag）。

- [ ] **Step 1: 写 CHANGELOG 段（遵循 Keep a Changelog 格式）**

`go-git-platform/CHANGELOG.md` 顶部：

```markdown
## [v1.17.0] - 2026-12-21

### Added

- **GitLab `ArchiveManager`**：`ArchiveRepo`/`UnarchiveRepo` 封装
  `Projects.ArchiveProject`/`UnarchiveProject`；`CapabilitySet.Archive` 可由
  `DeriveCapabilities` 识别。供 git-ferry 仓库搬迁双写 cutover 冻结源仓使用。
```

`git-ferry-core/CHANGELOG.md` 顶部：

```markdown
## [v0.84.0] - 2026-12-21

### Added

- **仓库搬迁双写 M1 基座**（设计 `git-ferry/docs/design/migration-dual-write-design.md`）：
  活动/仓库对/运行/元数据事件作业模型与 schema v25；`migration` 包阶段状态机与
  Git refs Parity；Service 活动 CRUD、prepare（预检 + 建目标仓 + 托管 SyncTask +
  源仓 webhook/规则接线）、verify、cutover（冻结/最终追平/门禁/回滚）。
  M1 仅支持 Git 双写：`metadata_types` 非空时 Prepare 明确报错（M2 启用元数据）。
```

`git-ferry/CHANGELOG.md` 顶部：

```markdown
## [v3.36.0] - 2026-12-21

### Added

- **仓库搬迁双写 M1 API**：`/api/v1/migrations`、`/api/v1/migration`（create/update/
  repo/add/prepare/verify/cutover/rollback/runs/parity）；项目作用域鉴权（read/write）
  与审计留痕；OpenAPI 契约同步。
```

- [ ] **Step 2: 版本对齐**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
go get github.com/yi-nology/go-git-platform@v1.17.0
GOWORK=off go mod tidy
GOWORK=off go build ./...
GOWORK=off go test ./... -race -count=1

cd /Users/zhangyi/my_project/gitlib-hub/git-ferry
go get github.com/yi-nology/git-ferry-core@v0.84.0 github.com/yi-nology/go-git-platform@v1.17.0
GOWORK=off go mod tidy
GOWORK=off go build ./...
GOWORK=off go test ./internal/pkg/swagger ./biz/handler/git_sync -count=1
```

Expected: 全部 PASS；`go.mod` 无 `replace`，版本为真实 tag。若 `v1.17.0`/`v0.84.0` 尚未发布到代理：先在 SDK/core 仓按各仓发版流程提交 CHANGELOG + `chore(release): vX` + tag 并推送（**需用户确认后执行**），再执行上面 `go get`；本地联调可用 `go.work` 但不得提交 `replace`。

- [ ] **Step 3: 全量静态门禁与 M1 手工验收清单**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
gofmt -l . && go vet ./... && go test ./... -count=1

cd /Users/zhangyi/my_project/gitlib-hub/git-ferry
gofmt -l . && go vet ./... && go test ./internal/pkg/swagger -count=1
```

验收清单（无真实 GitLab 环境时用单测 + 记录“未实测项”）：

- [ ] 单测覆盖：CRUD/阶段守卫、prepare 成功与失败（metadata 非空、目标非空）、verify 通过/失败、cutover 成功/归档失败/最终门禁失败回滚。
- [ ] `git-ferry-core` 全量 `go test ./... -count=1` 通过。
- [ ] `git-ferry` `go test ./internal/pkg/swagger -count=1` 通过（OpenAPI ↔ 路由双向一致）。
- [ ] 对照设计 §16：M1 范围之外的项（元数据双写、成员只读、Wiki/LFS、前端）在 PR/交付说明中明确列为 M2/M3 未实现，不在 M1 宣称。
- [ ] 用 `scripts/release-commit.sh` 分路径提交三仓的 CHANGELOG/go.mod/设计状态改动（未经用户确认不 push/tag）。

- [ ] **Step 4: 提交（仅当用户已授权提交时）**

```bash
cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core
git add CHANGELOG.md go.mod go.sum && git commit --only CHANGELOG.md go.mod go.sum -m "chore(release): v0.84.0 (migration M1 base)"

cd /Users/zhangyi/my_project/gitlib-hub/git-ferry
printf '%s\n' 'docs: 搬迁双写 M1 状态与 CHANGELOG v3.36.0' > /tmp/migration-release-msg.txt
scripts/release-commit.sh /tmp/migration-release-msg.txt CHANGELOG.md go.mod go.sum docs/design/migration-dual-write-design.md
```

---

## M2 / M3 说明

本计划只覆盖设计 §16 的 **M1**，产出可独立测试的 Git 双写闭环。M2（元数据种子重放/事件作业队列/周期回扫/删除传播/MR 状态映射/元数据 Parity/豁免/IID 对齐）与 M3（前端「搬迁」页、CLI/MCP/Skills、outbox 通知、真实跨实例 GitLab E2E 与故障注入、发版）分别在 M1 合入后各立一份 implementation plan，以本设计文档 §8–§15 为 spec。
