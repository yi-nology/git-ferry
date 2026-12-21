# 仓库搬迁双写 M2（元数据双写 + 事件/回扫/门禁）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 按设计 §8–§15 完成 M2：元数据全量种子（label/milestone/issue/comment/MR/CR comment/release/setting/protected branch/member/wiki）→ 事件驱动增量 + 周期回扫（含删除传播）→ 元数据 Parity/豁免 → cutover 角色恢复与最终门禁。

**Architecture:** 延续 M1 编排层：`migrationMetadata` 平台适配接口（SDK 实现 + 测试 fake）；`service/migration_metadata_*.go` 承担种子/收敛/回扫/事件应用/Parity；`migration_event_jobs` 持久作业队列 + worker 循环；`migration_waivers` 存储人工豁免；SDK 仅补 IssueComment.System 字段（识别系统备注，供跳过）。

**Tech Stack:** Go 1.27.5（Hertz/GORM/SQLite/MySQL）、`go-git-platform v1.18.0`（本地 go.work 先行）、`oekit/pkg/errors`、`oekit/logx`、`oekit/concurrency/async`。

**Spec:** `docs/design/migration-dual-write-design.md`（§8–§16，M2 范围）

## Global Constraints

- 依赖顺序：SDK（`IssueComment.System`，CHANGELOG v1.18.0）→ core（本计划）→ 壳层（M3 计划）；开发期用本地 `go.work`，发版前由 Task 收尾升级真实 tag。
- 错误只用 `github.com/oekit/pkg/errors`（禁 stdlib `errors`、禁 `fmt.Errorf(...%w...)`）；业务校验错误用 `migrationInvalid(...)`；日志用 `logx.Delegating` kv；禁止裸 `go func()`（统一 `async.GoSafe`）。
- 不修改已发布迁移：只追加 `Version: 27`；新模型同时登记 `allModels` 与迁移；新表/列用 `addTableColumnsIfMissing` 幂等写法。
- 共享工作树：`git add -A` 禁止；多个会话共用三仓 main，commit 只用 `git add <files> && git commit --only <files> -m ...`（壳层 `scripts/release-commit.sh`）；不 push/tag（发布由 controller 统一执行）。
- 元数据映射键统一：`SourcePlatform = srcPlat.Type`、`SourceRepo = srcOwner+"/"+srcRepo`、`TargetPlatform = tgtPlat.Type`、`TargetRepo = tgtOwner+"/"+tgtRepo`（与既有 `MigrateRepoMetadata` 口径一致）；`CampaignID = campaign.ID`。
- 单向双写铁律：只读源仓权威数据写入目标；目标只写 `migrationMetadata` 接口；不建反向任务；目标侧人工改动由 Parity/回扫发现并覆盖/告警。
- M2 移除 M1 的 `metadata_types` 拒绝闸门：`metadata_types` 为空 = 仅 Git（兼容 M1 测试）；非空必须逐项通过 `model.ValidateMigrationMetadataTypes`（invalid → `migrationInvalid`），并按依赖自动校验（`issue_comment` 需要 `issue`，`cr_comment` 需要 `pull_request`）。
- 现有 core 服务测试基线已全绿（`go test ./service -count=1`；若有其它会话失败先报告不修）。
- 每 Task TDD：先写失败测试 → 跑出预期 FAIL → 实现 → 聚焦+相关包 PASS → 提交。

---

## File Structure

| 文件 | 职责 |
|---|---|
| SDK `model/issue.go` / `adapter/gitlab/issues.go` / tests | `IssueComment.System bool` + GitLab `n.System` 映射 |
| `model/migration_metadata.go` | 元数据类型常量、`ValidateMigrationMetadataTypes`、`HasMigrationMetadataType`、`MigrationWaiver`、事件作业状态/类型常量 |
| `model/migration.go` | `MigrationRepo.EventWatermark` 字段 |
| `model/constants.go` / `model/init.go` / `model/migrate.go` | `TableMigrationWaivers`、allModels、v27（建 waiver 表 + `migration_repos.event_watermark`） |
| `repository/migration_repository.go` | Waiver / EventJob 仓储方法 + MigrationRepo 活跃列表/源仓查询 |
| `migration/metadata.go` | 纯函数：对象类型常量别名/元数据指纹（label/milestone/issue/comment/CR/CR comment/release/protection/setting）、IID 对齐判定、状态归一 |
| `service/migration_metadata_platform.go` | `migrationMetadata` 接口 + `sdkMigrationMetadata` 实现（capability 断言、分页拉全） |
| `service/migration_metadata_engine.go` | `metaSync` 引擎：映射 ensure/save、客户端 lookup、label/milestone ensure、issue/comment/MR/note/release/setting/protection/member 的 ensure 与收敛 |
| `service/migration_metadata_seed.go` | 种子编排（依赖顺序、IID 交错、run 记录、watermark 初始化） |
| `service/migration_metadata_events.go` | 事件入队（ReceiveWebhook hook + 扫描补漏）、SourceKey 解析、单事件权威回查应用 |
| `service/migration_metadata_sweep.go` | 周期回扫调度、全量收敛、删除传播、watermark 推进 |
| `service/migration_metadata_worker.go` | 持久作业队列 worker（认领/续租/完成/退避/毒丸）、生命周期接入 |
| `service/migration_metadata_parity.go` | 元数据 Parity 检查、waiver 应用、成员角色恢复（cutover） |
| `service/migration_metadata_test_helpers_test.go` | `fakeMigrationMetadata`（内存版源/目标对象仓库）与夹具 helper |
| `service/migration_metadata_test.go` / `..._events_test.go` / `..._parity_test.go` | 种子/事件/回扫/Parity/豁免/cutover 角色恢复测试 |
| `service/migration_prepare.go` / `migration_verify.go` / `migration_service.go` | 去 M1 闸门、接入 seed/parity/member restore/worker 装配 |
| `migration/parity.go` | `BuildParityReport` 支持 `Unsupported` 分类（Category=="unsupported" 且 Warn/Skip） |

---

### Task 1: SDK 增加 IssueComment.System（系统备注识别）

**Files:**
- Modify: `model/issue.go`, `adapter/gitlab/issues.go`, `docs/api-surface-v1.txt`, `CHANGELOG.md`
- Test: `adapter/gitlab/notes_test.go`（或同目录现有 notes 测试）

**Interfaces:**
- Produces: `model.IssueComment.System bool`（json `system,omitempty`）；GitLab `ListIssueComments`/`ListNotes` 返回的 comment 带正确 System 标记。core M2 依赖。

- [ ] **Step 1: 写失败测试** — 在 `adapter/gitlab/notes_test.go` 增加（沿用该文件 httptest/JSON 夹具风格）：
  - `TestListNotes_SystemFlag`：mock `GET /api/v4/projects/o%2Fr/merge_requests/7/notes`（Path 断言 `/api/v4/projects/o/r/merge_requests/7/notes`）返回两条 note：`{id:1,body:"human",system:false,...}`、`{id:2,body:"assigned to @a",system:true,...}`；断言第 2 条 `System == true`、第 1 条 false。
  - issue notes 同理至少断言系统备注 `System == true`（若现有 `issues` 测试文件更合适可放 `adapter/gitlab/issues_test.go`）。
- [ ] **Step 2: 跑测试确认 FAIL**：`cd /Users/zhangyi/my_project/go-git-platform && go test ./adapter/gitlab -run 'SystemFlag|System' -count=1`（预期 `System` 字段未定义编译失败）。
- [ ] **Step 3: 实现**
  - `model/issue.go` 的 `IssueComment` 增加：
    ```go
    // System 是平台系统备注(GitLab note.system / 机器人事件),搬迁同步时应跳过。
    System bool `json:"system,omitempty"`
    ```
  - `adapter/gitlab/issues.go` `convertIssueComment(n *gitlab.Note)` 设置 `System: n.System`。
  - 运行 goldens 失败时按仓内惯例更新 `docs/api-surface-v1.txt`（新增 `IssueComment.System` 行），确保 `go test ./internal/apisurface ./adapter/all ./contracttest` 全绿。
  - `CHANGELOG.md` 顶部加 `## [v1.18.0] - 2026-12-21` Added：`IssueComment.System`（GitLab adapter 填充，搬迁双写跳过系统备注用）。
- [ ] **Step 4: 验证**：`go test ./model ./adapter/gitlab ./contracttest ./adapter/all ./internal/apisurface -count=1` 全 PASS；`gofmt -l` 干净；`M go.work.sum` 不提交。
- [ ] **Step 5: 提交**：`git add model/issue.go adapter/gitlab/issues.go adapter/gitlab/notes_test.go docs/api-surface-v1.txt CHANGELOG.md` + `git commit --only <同名列表> -m "feat(model): IssueComment.System 识别系统备注（GitLab 映射）"`。

---

### Task 2: core 元数据模型/校验/schema v27 + 作业队列与豁免仓储

**Files:**
- Create: `model/migration_metadata.go`
- Modify: `model/migration.go`, `model/migration_mapping.go`（对象类型常量）、`model/constants.go`, `model/init.go`, `model/migrate.go`
- Modify: `repository/migration_repository.go`
- Test: `model/migration_metadata_test.go`, `model/migrate_v27_test.go`, `repository/migration_metadata_repository_test.go`

**Interfaces:**
- Produces（model）：
  - `MigrationMetadataLabel="label"`, `...Milestone="milestone"`, `...Issue="issue"`, `...IssueComment="issue_comment"`, `...PullRequest="pull_request"`, `...CRComment="cr_comment"`, `...Release="release"`, `...WikiPage="wiki_page"`, `...ProtectedBranch="protected_branch"`, `...Member="member"`, `...Setting="setting"`；`SupportedMigrationMetadataTypes() []string`（返回上述顺序）；`ValidateMigrationMetadataTypes(types []string) error`（非法值/依赖缺失 → 普通 error，供 service 转 `migrationInvalid`）；`HasMigrationMetadataType(types []string, t string) bool`。
  - 映射对象类型常量扩展：`MigrationObjectIssueComment="issue_comment"`, `MigrationObjectCRComment="cr_comment"`, `MigrationObjectRelease="release"`, `MigrationObjectWikiPage="wiki_page"`, `MigrationObjectLabel="label"`, `MigrationObjectMilestone="milestone"`, `MigrationObjectProtectedBranch="protected_branch"`, `MigrationObjectMember="member"`。
  - `MigrationWaiver{ID uint; CampaignID, RepoID uint; Category, Key, Reason, WaivedBy string; CreatedAt time.Time}`（表 `migration_waivers`，唯一索引 `(repo_id, category, key)`）。
  - 事件作业常量：`MigrationEventKindEvent="event"`, `MigrationEventKindSweep="sweep"`；`MigrationEventStatusPending/Running/Succeeded/Failed/Exhausted`；`MigrationEventMaxAttempts = 5`。
  - `MigrationRepo.EventWatermark uint`（`json:"event_watermark" gorm:"not null;default:0"`）。
- Produces（repository）：
  - `MigrationWaiverRepository`：`NewMigrationWaiverRepository(db)`；`Upsert(ctx, *model.MigrationWaiver) error`（OnConflict on repo_id/category/key 更新 reason/waived_by）；`ListByRepo(ctx, repoID uint) ([]*model.MigrationWaiver, error)`；`Delete(ctx, repoID uint, category, key string) error`。
  - `MigrationEventJobRepository`：`NewMigrationEventJobRepository(db)`；`EnqueueEvent(ctx, *model.MigrationEventJob) (bool, error)`（`(repo_id,event_id)` 冲突 DoNothing）；`EnqueueSweep(ctx, *model.MigrationEventJob) error`；`ClaimDue(ctx, owner string, now time.Time, lease time.Duration, limit int) ([]*model.MigrationEventJob, error)`（选 `status IN (pending, failed)` 且 `next_attempt_at` 为空或 `<= now`，或 `status=running` 且 `lease_until < now`；逐条条件 UPDATE CAS 成 running/owner/lease_until/attempt+1，sqlite 单连接亦可；返回认领成功行）；`Complete(ctx, jobID uint) error`（status=succeeded, lease_until=nil, last_error=""）；`RequeueOrExhaust(ctx, jobID uint, cause error, now time.Time) error`（attempt >= MaxAttempts → exhausted；否则 status=pending、next_attempt_at = now + 指数退避 30s*2^(attempt-1) 封顶 10m、last_error=cause、owner/lease 清空）；`ListByRepo(ctx, repoID uint, limit int) ([]*model.MigrationEventJob, error)`。
  - `MigrationRepoRepository` 增：`ListActive(ctx) ([]*model.MigrationRepo, error)`（state IN dual_write/verifying/cutover）；`ListBySourceRepo(ctx, sourceRepoKey string) ([]*model.MigrationRepo, error)`。
- Schema v27：建 `migration_waivers`；`migration_repos` 增列 `event_watermark`（`integer NOT NULL DEFAULT 0`）；登记 allModels；`migrate_v27_test.go` 覆盖旧表升级 + 重复 Apply 幂等。

- [ ] **Step 1: 写失败测试**：`model/migration_metadata_test.go`（合法/非法类型、依赖校验：`issue_comment` 无 `issue` 报错、`cr_comment` 无 `pull_request` 报错、空列表合法）；`model/migrate_v27_test.go`（先 AutoMigrate 旧 `MigrationRepo`/`MigrationCampaign` 等表，模拟缺列/缺表后 Apply v27，断言表/列/索引存在且重复 Apply 幂等）；`repository/migration_metadata_repository_test.go`（waiver upsert/list/delete；job EnqueueEvent 同 event 二次为 false、EnqueueSweep 多条、ClaimDue 领取并置 running、Complete、RequeueOrExhaust 退避与 exhausted）。
- [ ] **Step 2: 跑测试确认 FAIL**：`cd /Users/zhangyi/my_project/gitlib-hub/git-ferry-core && go test ./model ./repository -run 'MigrationMetadata|MigrationV27|MigrationEventJob|MigrationWaiver' -count=1`。
- [ ] **Step 3: 实现**（按 Interfaces 精确签名；`model/migration_metadata.go` 依赖 `strings`/`time`/`errors` oekit；v27 用 `addTableColumnsIfMissing` + `AutoMigrate(&MigrationWaiver{})` + `HasIndex` 守卫；仓储遵循现有 `base`/raw DB 混合模式与 `OnConflict` 用法）。
- [ ] **Step 4: 验证**：`go test ./model ./repository -run 'MigrationMetadata|MigrationV27|MigrationEventJob|MigrationWaiver' -count=1` PASS；`go test ./model ./repository -count=1` PASS；gofmt/vet 干净。
- [ ] **Step 5: 提交**：`git add <files>` + `git commit --only <files> -m "feat: migration metadata types, waivers schema v27 and event job repository"`。

---

### Task 3: 元数据平台适配 + 引擎基础 + 种子（label/milestone/issue/comment）

**Files:**
- Create: `migration/metadata.go`, `service/migration_metadata_platform.go`, `service/migration_metadata_engine.go`, `service/migration_metadata_seed.go`, `service/migration_metadata_test_helpers_test.go`
- Modify: `service/service.go`（Service 字段 `migMeta migrationMetadata` + 注入 `&sdkMigrationMetadata{svc: svc}`）、`service/migration_test_helpers_test.go`（`newMigrationTestService` 默认注入 fake，返回签名不变或新增访问器）
- Test: `migration/metadata_test.go`, `service/migration_metadata_test.go`

**Interfaces:**
- `migrationMetadata`（`service/migration_metadata_platform.go`）：至少覆盖本 Task 与 Task 4 全部对象方法（标签/里程碑/Issue/Issue 评论/CR/CR 备注/Release/Repo 设置/保护分支/成员），签名使用 SDK 类型：
  - `ListLabels(ctx,p,owner,repo) ([]*sdkmodel.Label,error)`；`CreateLabel(opts sdkprov.CreateLabelOptions)`；`UpdateLabel(name, opts sdkprov.UpdateLabelOptions)`；`DeleteLabel(name) error`
  - `ListMilestones(ctx,p,owner,repo) ([]sdkmodel.Milestone,error)`；`CreateMilestone(opts CreateMilestoneOptions)`；`UpdateMilestone(number, opts UpdateMilestoneOptions)`；`DeleteMilestone(number) error`
  - `ListIssues`（分页拉全）、`GetIssue`、`CreateIssue`、`UpdateIssue`、`CloseIssue`、`ReopenIssue`、`ListIssueComments`、`CreateIssueComment`、`UpdateIssueComment`、`DeleteIssueComment`
  - `ListCRs`（分页拉全）、`GetCR`、`CreateCR`、`UpdateCR`、`CloseCR`、`ReopenCR`、`ListCRNotes`（优先 `NoteManager.ListNotes`，否则 `ListCRComments`）、`CreateCRNote`（`DiffManager.CreateNote`）、`UpdateCRNote`（`NoteManager.UpdateNote`）、`DeleteCRNote`（`DiffManager.DeleteNote`）
  - `ListReleases`、`GetReleaseByTag`、`CreateRelease`、`UpdateRelease`、`DeleteRelease`
  - `GetRepo`、`UpdateRepo`；`ListBranchProtections`、`CreateBranchProtection`、`UpdateBranchProtection`、`DeleteBranchProtection`；`ListCollaborators`、`AddCollaborator`、`RemoveCollaborator`
  - 每个方法通过 `sdkMigrationMetadata.prov(p)` 取 provider，按 `Capabilities()`/类型断言能力；缺能力返回 `errors.Newf("platform %s does not support ...", p.Type)`。分页 ListIssues/ListCRs 用 `sdkrt.EachBounded` 风格循环 Page=1.. 直至短页（PerPage=sdkprov.MaxPerPage）。
- 测试 fake `fakeMigrationMetadata`：内存保存源/目标两套对象（labels/milestones/issues/comments/CRs/notes/releases/repo info/protections/collaborators），按 `(owner+"/"+repo)` 分桶；实现全部 `migrationMetadata` 方法并记录写调用；提供 `seedSource*` helper 便于测试；可注入写错误/计数。
- `service/migration_metadata_engine.go`：
  - `type metaSync struct { svc *Service; meta migrationMetadata; c *model.MigrationCampaign; policy model.MigrationPolicy; mr *model.MigrationRepo; srcRepo, tgtRepo *model.Repo; srcPlat, tgtPlat *model.Platform; members map[string]string; targetMembers map[string]string; degraded []string }`
  - 构造 `newMetaSync(...)`（`svc.migMeta`）；source/target coords helper；mapping helper：`findMapping(ctx,objType,key)`, `beginMapping(ctx,objType,key)`（CreatePending，若已存在返回现有；旧 failed 可重试）、`saveConverged(ctx,m,fp)`, `markMappingFailed`；`mappingTargetNumber(...)`。
  - 指纹函数调用 `migration.*Fingerprint`（`migration/metadata.go` 纯函数：`LabelFingerprint`, `MilestoneFingerprint`, `IssueFingerprint`, `IssueCommentFingerprint`, `CRFingerprint`, `CRCommentFingerprint`, `ReleaseFingerprint`, `BranchProtectionFingerprint`, `NormalizeMemberPermission`, `NormalizeCRStateForTarget`；sha256 十六进制）。
  - `ensureLabel(ctx,name,color,desc)`、`ensureMilestone(ctx,srcMilestone,targetMilestoneNumber)`、`ensureIssue(ctx,srcIssue,ctxData)`（含 labels/milestone 映射、assignees 映射：`policy.MemberMap[src]` 或同用户名且存在于目标成员；否则省略并记 degraded）、`convergeIssueState`（state closed→CloseIssue；reopen→ReopenIssue）、`ensureIssueComment(ctx,issueNumber,comment)`（system 跳过返回 nil；mapping key strconv(comment.ID)）。
  - `seedLabels`, `seedMilestones`, `seedIssuesAndComments`（按 source IID 数字升序；创建前开始 mapping pending；已存在映射则收敛；删除传播留给 sweep）。
- `service/migration_metadata_seed.go`：`seedRepoMetadata(ctx,c,policy,mr,srcPlat,tgtPlat,srcRepo,tgtRepo) error`：构造 metaSync；按序调用 `seedLabels`（若 label 或 issue/pull_request 请求）、`seedMilestones`（若 milestone 或 issue/pull_request 请求）、`seedIssuesAndComments`（若 issue 请求；comments 若 issue_comment 请求）。写 `MigrationRun` kind `seed_meta` 由调用方负责（Task 4）。
- 现有 M1 测试兼容：`service/migration_test_helpers_test.go` 的 `newMigrationTestService` 注入 `svc.migMeta = newFakeMigrationMetadata()`；M1 测试中 `TestPrepareMigration_RejectsMetadataTypesInM1` 在 Task 4 更新，本 Task 先保持 prepare 未接元数据（原有 gate 暂留），只保证测试编译与新增单测通过。

- [ ] **Step 1: 写失败测试**：
  - `migration/metadata_test.go`：指纹稳定性/敏感性（标签颜色变则变、issue labels 排序无关）、`NormalizeMemberPermission`（reporter/read→read 等）、`NormalizeCRStateForTarget`（merged→closed 等）。
  - `service/migration_metadata_test.go`：建立 campaign/repo fixture（复用 `seedMigrationPlatforms`/`createMigrationCampaignWithRepo` 风格但直接存模型 + `fakeMigrationMetadata` 源数据），调用 `seedRepoMetadata`（或 metaSync 方法）覆盖：
    1. label/milestone/issue（含 closed、labels、milestone、assignee 映射）/comment（含 system 跳过）种子正确写入 fake target 并生成 mapping（status converged、CampaignID 正确、target number 回填）。
    2. 重跑幂等：第二次 seed 不产生重复 create 调用（写计数不增），只收敛差异（修改 source title 后重跑触发一次 UpdateIssue）。
    3. pending 映射续跑：预置 pending mapping + target 已有对象场景不重复创建（可按方法粒度测）。
    4. 缺失依赖/不支持能力错误传播。
- [ ] **Step 2: 跑测试确认 FAIL** 后实现。
- [ ] **Step 3: 验证**：`go test ./migration ./service -run 'TestMigrationMetadata|TestMeta|TestSeed' -count=1` 与 `go test ./migration -count=1` PASS；`go test ./service -count=1` PASS（既有测试仍绿）；gofmt/vet。
- [ ] **Step 4: 提交**：`git add <files>` + `git commit --only <files> -m "feat: migration metadata platform adapter and seed engine (labels/milestones/issues/comments)"`。

---

### Task 4: 种子补齐（MR/备注/Release/设置/保护分支/成员/Wiki）+ Prepare 接入

**Files:**
- Modify: `service/migration_metadata_engine.go`, `service/migration_metadata_seed.go`, `service/migration_prepare.go`, `service/migration_verify.go`, `service/service.go`
- Test: `service/migration_metadata_test.go`, `service/migration_service_test.go`, `service/migration_review_fixes_test.go`（更新 M1 移门测试）

**Interfaces / 行为：**
- 引擎新增：`seedCRsAndNotes`（source CRs 与 issues 合并按数字 IID 升序交错创建；元数据类型同时含 issue & pull_request 时交错；单独请求时只排对应列表）：
  - CR 创建：`CreateCR{Title,Description,SourceBranch,TargetBranch,Labels,Draft:false}`（不向目标传 Draft=true 避免 SDK ErrDraftNotSupported；source Draft=true 记 degraded 警告）。若 source state 为 closed/merged：创建后 `CloseCR`；merged 时用 `CreateCRNote` 加一条说明「Mirrored from source merged MR !N (sha)」。
  - CR 收敛：指纹当前 source（title/desc/state 归一/labels/branches）；`UpdateCR{Title,DescriptionPatch,LabelsPatch?}` —— 注意 SDK UpdateCR 无 labels 字段，labels 用 `UpdateCRLabels(ctx,p,owner,repo,number,labels)`（需在 `migrationMetadata` 增 `UpdateCRLabels` 方法并在 Task 3 接口补齐实现；若 Task3 未含需在此 Task 加）。状态：source open 且 target != open → ReopenCR；source closed/merged 且 target open → CloseCR。不调用 MergeCR。
  - CR 备注：`ListCRNotes`；skip `comment.System`；mapping objectType `cr_comment` key 源 comment ID；create via `CreateCRNote`（返回 string ID 回填 target）；update via `UpdateCRNote`；body 相同跳过。
  - 删除传播 helper `deleteMissingComments` 等留给 sweep（Task 6）。
- `seedReleases`：source releases 全部；mapping key=tag；target GetReleaseByTag：ErrNotFound → CreateRelease；存在则比较 title/body/draft/prerelease，不同 UpdateRelease（Name/Body 指针，Draft/Prerelease 指针）；记录 release 附件清单到 degraded（「Release assets not replicated」）。
- `seedSettings`：`GetRepo` 源/目标；比较 Description/DefaultBranch/Private；差异调用 `UpdateRepo`（Description/DefaultBranch/Private*）；mapping 不需要。
- `seedProtectedBranches`：List 源/目标；key=`RuleName` 非空取 RuleName 否则 BranchName；不存在 CreateBranchProtection（字段映射：RequiredApprovingReviews/RequiredStatusChecks/AllowForcePushes/AllowDeletions/EnablePush/EnablePushWhitelist/PushWhitelistUsernames/Teams/DeployKeys/RequireSignedCommits/ProtectedFilePatterns）；存在则比较规范化指纹，差异 UpdateBranchProtection（指针字段）；mapping objectType protected_branch targetNumber=key。
- `seedMembers`：
  - 源 collaborators；targetUser = policy.MemberMap[src.Username]，为空则跳过（degraded：「member <u> unmapped, skipped」）？设计说 map 未映射可同名；采用：若 policy.MemberMap 有值用之；否则同名（若目标 Add 失败 later? 先不验证目标用户存在；由调用结果决定）。若 targetUser=="" skip。
  - 目标已存在成员：规范化权限已为 read → no-op；否则 RemoveCollaborator + AddCollaborator(targetUser, "read")（读权限常量化：add "read"）；目标不存在 → AddCollaborator(targetUser,"read")。
  - mapping objectType member sourceNumber=src.Username, targetNumber=targetUser, fingerprint=`sha256("member:"+targetUser+":read")`；status converged。
  - 注意：只处理源列出的成员；不动目标其它成员/机器人。
- `seedWiki`：若 policy 包含 `wiki_page`：prepare 创建的 SyncTask 设置 `SyncWiki: true`（已有 task 复用则通过 UpdateTask 把 SyncWiki 置 true）；若 policy 包含 issue/pull_request 且环境需 LFS? 设计提到 LFS：`GitLFS` 由 policy? 无 policy 字段；按源仓探测不可得，保持 false；在 parity unsupported/warnings 记录「LFS 未检测/未启用」？M2 设计 §16 M1/M2 未强制 LFS；在 PrepareReport/CHANGELOG 说明。Wiki 不建 mapping；Prepare 的 task 创建/更新时带上 SyncWiki。
- Prepare 接入：
  - `CreateMigrationCampaign`：校验 `policy.MetadataTypes = req.MetadataTypes`（空允许），调用 `model.ValidateMigrationMetadataTypes` 失败 → `migrationInvalid`。
  - `PrepareMigration`：移除 `ErrMigrationMetadataUnsupported` 返回；`policy.MetadataTypes` 非空则校验；`prepareRepoSteps`：创建 SyncTask 时 `SyncWiki: model.HasMigrationMetadataType(policy.MetadataTypes, model.MigrationMetadataWikiPage)`（已有 task 时分现有 UpdateTask 读 SyncWiki 指针不存在 → UpdateTask 设置 true 需通过 `s.UpdateTask(ctx,&model.UpdateTaskRequest{Key:taskKey, SyncWiki:&true})` 若 task.SyncWiki 为 false）。Git 种子+默认分支对齐之后：
    - 读取/初始化 `mr.EventWatermark` 为当前源仓 webhook_events 最大 ID（供事件扫描，调用 repository 方法 `MaxEventIDByRepo`? Task 6 会加；本 Task 可先留 0，由 Task 6 处理）。
    - 调用 `seedRepoMetadata(...)`，记录 `MigrationRun` kind `seed_meta`（成功/失败带 summary：degraded 列表）。失败 → prepare 失败留 prepare 可重试（幂等 seed）。
    - 仅当 policy.MetadataTypes 非空时调用；为空保持 M1 Git-only 行为。
  - 更新旧的 M1 测试：`TestPrepareMigration_RejectsMetadataTypesInM1` 改为验证非法 metadata type 拒绝（`migrationInvalid`）与合法 metadata types 触发 seed（使用 fake metadata）；`TestVerify...` 中对 `ErrMigrationMetadataUnsupported` 的断言移除（若存在）；`wiring_test` 增加 `migMeta` 非 nil 断言。
  - `service/service.go` NewService 注入 `svc.migMeta = &sdkMigrationMetadata{svc: svc}`（若 Task 3 未完成则本 Task 完成）。
- [ ] **Step 1: 写失败测试**（metadata seed 全对象 + prepare 端到端：带 metadata_types 的 campaign prepare 后 target fake 有对象、MappingMapping 记录齐全、seed_meta run 记录、非法类型被拒；空 metadata_types 仍 Git-only 不调 metadata）。
- [ ] **Step 2: 实现 + 跑测试**：`go test ./service -run 'TestMigrationMetadata|TestPrepareMigration|TestSeed' -count=1` 与 `go test ./service -count=1` PASS；gofmt/vet。
- [ ] **Step 3: 提交**：`git add <files>` + `git commit --only <files> -m "feat: migration metadata seed for MR/notes/releases/settings/protections/members/wiki + prepare wiring"`。

---

### Task 5: 元数据 Parity + 豁免 + cutover 角色恢复/最终门禁

**Files:**
- Modify: `service/migration_metadata_parity.go`（新建）、`service/migration_verify.go`、`service/migration_service.go`、`migration/parity.go`
- Test: `service/migration_metadata_parity_test.go`、`service/migration_service_test.go`

**Interfaces / 行为：**
- `migration/parity.go`：`BuildParityReport` 若 `Check.Category == "unsupported"` 且状态为 `warn` 或 `skip`，同时 append 到 `Unsupported`（以及 warn 计数/警告）；新增 `ApplyWaivers(rep *ParityReport, waived map[string]string) *ParityReport`? 在 service 实现更合适；在 `migration` 加纯函数 `WaiveCheck(c Check) Check` 或改状态逻辑。约定：waiver 匹配 `Category + "|" + Key`，仅允许驳回的 fail 转为 warn（detail 前缀 `waived: <reason>; `），重新计算 Blocking/Passed；禁止豁免类别 `mapping`、`iid`、`refs`（data-loss/一致性类）。
- `service/migration_metadata_parity.go`：
  - `verifyRepoParity(ctx,c,policy,mr) (*migration.ParityReport, error)`：调用 `verifyRepoRefs` + 若 metadata types 非空调用 `verifyRepoMetadata`；合并 `MergeParityReports`；补齐 `mr.SourceRepoKey` 前缀（与 refs 检查一致）。
  - `verifyRepoMetadata`: 构造 metaSync 并逐类型检查（只检查 policy.MetadataTypes 请求项）：
    - `verifyMappings`: 查询 `migrationMappings.ListByCampaign(campaignID)` 过滤 `SourceRepo==srcCoord && TargetRepo==tgtCoord`（或按 repo pair 过滤全部），任一 status ∈ pending/failed → fail `category=mapping key=<objType>/<srcKey>`；映射记录 targetNumber 空 → fail。
    - `label`: 源/目标 label 列表比对 name+color+description；源有目标无/不一致 → fail `label/<name>`；目标多出 → warn。
    - `milestone`: 源 milestone 标题/desc/截止/状态 vs 目标（通过 mapping targetNumber 或按标题）；缺失/不一致 fail。
    - `issue`: 对每个源 issue（排除 IsPullRequest）→ mapping 存在且 converged；target `GetIssue(ctx,targetNumber)`；比较 title/body/state/labels(排序)/milestone 映射名；不一致 fail；目标存在但无 mapping 的 issue → fail（旁路）？ 为避免系统生成对象，只对 target issue numbers 集合 minus mapping.targetNumbers 且非源对象 → warn/fail? 用 fail `issue/extra:<n>`（目标只读期不应出现）。system/cross-ref不比对。
    - `issue_comment`: 源每个非 system comment → mapping + 目标 issue comments 中 ID == targetNumber 且 body 相等；缺失 fail；source system comments 跳过。
    - `pull_request`: 源每个 CR → mapping + target GetCR；title/description/labels/branches 相等；state 按 `NormalizeCRStateForTarget`（merged→closed）；source Draft 且 target !Draft → warn `unsupported/draft/<number>` 并计入 Unsupported；目标旁路 MR → fail `pull_request/extra:<n>`。
    - `cr_comment`: 源非 system notes → mapping + `ListCRNotes(target MR)` 按 targetNumber 找 body 相等；目标多出未映射 → fail? 只检查映射对象 body；缺少 fail。
    - `release`: 每个源 release → mapping + `GetReleaseByTag(target,tag)` 比较 title/body/draft/prerelease；缺失/不一致 fail；源 Attachments（Assets 非空）→ warn `unsupported/release_assets/<tag>`.
    - `setting`: 源/目标 GetRepo 比较 Description/DefaultBranch/Private；不一致 fail `setting/<field>`。
    - `protected_branch`: 源/目标 rules 规范化指纹比对；缺失/不一致 fail；多出 fail? fail。
    - `member`: 源 collaborators 经 `member_map` 映射 targetUser；每个映射 user：目标 collaborators 中存在且 `NormalizeMemberPermission(permission)=="read"`（双写期只读）→ pass；不存在/权限非只读 → fail `member/<src>`；未映射（member_map 未配且同名? 同名为映射）; 若 Add 失败过? 若源无对应目标用户名称未知，这里只按同名视为映射；未映射不产生 fail，但在检查中加 warn `member/unmapped` 若 `member_map` 显式缺失且 target 未找到同名？简化：seed 阶段若 member_map 没有且 Add 目标成功则同名为映射；parity 只校验 mapping 表中 member 行对应 target user 权限为 read。未映射 user 在 seed 未建 mapping → parity 生成 warn `member/<src>: unmapped`（不阻塞）。
    - `wiki_page`: 若请求 wiki_page：检查托管 SyncTask.SyncWiki == true → pass/fail `wiki/sync_enabled`；真实 wiki refs 校验作为 Task 6 sweep 一部分？M2 parity 至少检查 SyncWiki 配置，并在 `unsupported` 说明「wiki ref 逐页比对依赖 git 同步任务对账」？风险：设计要求 HEAD/tree 对比。可调用 `verifyWikiRefs`：若 `mr.WikiSyncTaskKey`? M1 未建 wiki task；用 SyncWiki on main task。暂以 `wiki/sync_task` pass 并加 `unsupported/wiki_refs` warn? 为满足验收，应真正比对 wiki refs；实现 `collectWikiRefs` 走 `executor.WikiRepoURL` + gitbackend gogit clone 到临时目录 `NoCheckout:true`, `SingleBranch`? then `ListBranches(ctx, dir)` 获取 `BranchDetail` 列表（need inspect fields; if no SHA? let's check later; skip if BranchDetail lacks SHA → use `git ls-remote`?）。Plan note: 实现 `verifyWikiRefs` 使用 `gitbackend.NewGoGitBackend` + Clone(temp, NoCheckout:true) + ListBranches 比较 branch 名+sha；源无 wiki（clone 返回 not found / ErrRepoNotFound）视为空快照。若实现受阻可在检查中返回 `unsupported/wiki_refs` warn 并在报告注明，由 Task 6/最终 review 决定。 (让实现者查看 BranchDetail 字段.)
  - `AddMigrationWaiver(ctx, repoID uint, category, key, reason, waivedBy string) (*model.MigrationWaiver,error)`：校验含 `migrationInvalid` 禁豁免类别（mapping/iid/refs）、reason 非空；Upsert；写审计由壳层。
  - `ListMigrationWaivers(ctx, repoID uint) ([]*model.MigrationWaiver,error)`；`DeleteMigrationWaiver(ctx, repoID,category,key)`。
  - `applyWaivers(ctx, repoID, rep)`：读取 waivers，匹配 fail checks 转 warn，重建 report（`migration.BuildParityReport(checks)` 后再补 unsupported? Better implement `migration.RebuildParityReport(checks)` exported; BuildParityReport already computes from checks; do transformation on checks then BuildParityReport）。
- Verify 集成：`VerifyMigration` 去掉 `ErrMigrationMetadataUnsupported` 早退；对每个 repo 调 `verifyRepoParity`（refs + metadata），并把 waivers 应用于单仓报告再存储/合并；查询 repo waivers 失败 → fail-closed。阶段推进逻辑不变。
- Cutover 集成：
  - 移除 `ErrMigrationMetadataUnsupported` 早退。
  - 最终门禁 `verifyRepoParity` + waivers。
  - 步骤 4（启用目标）前对每个 repo 调 `restoreTargetMemberRoles(ctx,c,policy,mr)`：重新 List source collaborators；对每个 member mapping（或 policy.MemberMap）计算目标用户名与源权限归一（read/write/admin；GitLab owner/maintainer→admin, developer→write, reporter/guest→read）；`AddCollaborator` 更新（实现 adapter helper `SetCollaboratorRole`: list target; if exists same role no-op; if exists different → Remove+Add；不存在 Add）；记录 MigrationRun kind? 可写 summary warnings；失败 → 走 rollback（已冻结源仓解冻）而非启用。
  - 将 `target_writable=true` 更新放 restore 之后；失败回滚。
  - Outbox 发布：在 VerifyMigration / Cutover 结局调用 `publishMigrationOutbox(ctx, topic, campaignKey, summary)` 写 `model.OutboxEvent`（Topic：`migration.parity_passed` / `migration.parity_failed` / `migration.drift`；常量加在 model/outbox_event.go；TaskKey `"migration:"+campaign.Key`，RunID 0，Status；Payload JSON 摘要）。注意既有 outbox 派发按 RunID 关联，测试只断言落库即可。失败记录日志不阻断主流程（但用 logx）。
- 测试（`migration_metadata_parity_test.go`）：fake metadata 源/目标一致 → parity pass（含系统备注跳过、merged MR 归一通过）；目标缺对象/指纹不一致 → fail；mapping pending → fail；豁免后 pass（mapping/iid 豁免被拒）；cutover 前成员角色恢复调用（fake target 成员权限从 read 变 write/admin）并断言发生在 target_writable 之前；Verify 存储报告含 metadata 检查；metadata_types 空仍仅 refs。
- 更新既有测试：M1 prepare/verify/cutover 测试中 `MetadataTypes` 空仍通过；去除任何 `ErrMigrationMetadataUnsupported` 预期；wiring test 断言 `svc.migMeta`。
- [ ] **Step 1: 写失败测试** → **Step 2: 实现** → **Step 3: 验证** `go test ./migration ./service -run 'TestMigrationMetadata|TestVerify|TestCutover|TestRollback|TestWaiver|TestParity' -count=1` + `go test ./migration ./service -count=1` PASS → **Step 4: 提交** `git commit --only <files> -m "feat: migration metadata parity, waivers, cutover member role restore"`。

---

### Task 6: 事件入队/权威回查 worker + 周期回扫 + 删除传播 + 生命周期

**Files:**
- Create: `service/migration_metadata_events.go`, `service/migration_metadata_sweep.go`, `service/migration_metadata_worker.go`
- Modify: `service/webhook.go`（ReceiveWebhook 后调用入队）、`service/service.go`（Service 字段 `migrationJobs *repository.MigrationEventJobRepository`、`migrationWaivers *repository.MigrationWaiverRepository`、`migMeta`；NewService 注入并启动 worker/sweep 循环）、`service/bootstrap.go`（initRepositories 增加两个仓储）、`service/wiring_test.go`、`model/outbox_event.go`（若不在此前加）
- Test: `service/migration_metadata_events_test.go`, `service/migration_metadata_worker_test.go`

**Interfaces / 行为：**
- 仓储补齐：`WebhookEventRepository`（或 migration repository）新增：
  - `MaxEventIDByRepo(ctx, repoKey string) (uint, error)`；
  - `ListEventsAfter(ctx, repoKeys []string, afterID uint, limit int) ([]*model.WebhookEvent, error)`（按 id asc）。
  - `MigrationRepoRepository.ListActive` 已有 Task 2。
- 入队（`migration_metadata_events.go`）：
  - `enqueueMigrationEvent(ctx, repoKey string, ev *model.WebhookEvent) error`：查 `ListBySourceRepo(repoKey)`；对每个迁移 repo 加载 campaign（active phase ∈ dual_write/verifying/cutover 且 !terminal，repo state 同）与 policy；仅当 metadata_types 非空且事件类型相关（eventType 前缀 `issue`/`cr`/`comment`）才入队；解析 source key：
    - GitLab raw payload JSON 解析：object_kind=issue → object_type `issue`, source_key `strconv(iid)`；merge_request → `pull_request` + iid；note → noteable_type? Use payload: if top-level `issue` object non-empty → `issue_comment` source_key `fmt.Sprintf("issue:%d:%d", issue.iid, note.id)`; if `merge_request` non-empty → `cr_comment` source_key `fmt.Sprintf("mr:%d:%d", mr.iid, note.id)`。（note id = object_attributes.id；issue/mr iid from embedded object.iid）
  - `ReceiveWebhook`：在 `CreateWebhookEvent` 成功后、启动 applyRules goroutine 前后调用 `enqueueMigrationEvent`（失败用 `logx.Warn`，由扫描补齐，不影响 webhook 200）；签名/解析使用已存 whEvent。
  - `scanMissedMigrationEvents(ctx)`：所有 migration repos（state active/dual_write/verifying/cutover，campaign phase 允许），对每个 repo：maxID = `MaxEventIDByRepo`；after= `mr.EventWatermark` clamp <= maxID；取 `ListEventsAfter(sourceRepoKey list, after, 200)`；逐个 event：相关类型则 enqueue（唯一约束幂等），并将 repo.EventWatermark 推进到本批最大 event ID（UpdateFields）。worker tick 定期调用（如每 30s）或与 sweep 同循环；测试直接调用。
- 事件应用（`migration_metadata_events.go`）：
  - `processMigrationEventJob(ctx, job *model.MigrationEventJob) error`：加载 campaign（相态允许）、repo pair、platforms/repos；构造 metaSync；按 job.ObjectType：
    - `issue`：`GetIssue(src, key)` → 不存在 → 若 PropagateDeletes 则按 issue mapping 关闭/删除？删除传播策略：Issue 关闭（CloseIssue target）并 mapping status? 用 mapping target number；对删除统一采用 `propagateDeletes`: 源不存在时：issue/MR → CloseCR/CloseIssue target；comment → DeleteNote/DeleteIssueComment；release → DeleteRelease；label/milestone/protection/member handling sweep only? Event only issues/MRs/comments; sweep handles deletes for all. For issue event: if GetIssue err is sdkprov.IsNotFound → close target if mapping exists & propagateDeletes; return. else converge issue (+ comments? no).
    - `issue_comment`: parse key `issue:<iid>:<noteID>`；GetIssue(src,iid) to ensure issue; ensure parent issue converged; fetch ListIssueComments(src,iid) find note ID; if found and !System → ensureIssueComment; if missing → delete target comment mapping if propagateDeletes.
    - `pull_request`: GetCR → converge CR (ensureCR).
    - `cr_comment`: parse `mr:<iid>:<noteID>`；ensure parent CR converged; fetch ListCRNotes(src,iid); find note ID; skip system; ensureCRComment; missing → delete if propagateDeletes.
  - `applyEventJobWithRetries`：调 process；错误时 `RequeueOrExhaust`；成功 `Complete`。若错误是 not-found source + propagate false → complete with no-op.
  - Worker：
    - `processMigrationJobsOnce(ctx) (int, error)`：ClaimDue(owner=svc.instanceID, now, lease=2m, limit=10)；逐个处理；Update/Complete/Requeue；返回处理数。
    - 后台循环 `startMigrationWorker(bgCtx)`：ticker 2s 调 processMigrationJobsOnce；错误 logx warn；每 N 次（e.g. 30s）调 scanMissedMigrationEvents 和 scheduleMigrationSweeps。NewService 在启动其他 loop 附近调用 `svc.startMigrationWorker(bgCtx)`；Stop 已通过 wg/bgCancel? 检查现有 loop 模式，用 `async.GoSafe` + `s.wg`+`s.bgCtx` 或现成 loop runner；确保测试 `t.Cleanup(svc.Stop)` 不挂起。可提供 Option `WithDisableMigrationWorker`? 测试可能不想后台 worker 抢 job；默认 worker tick 2s 可能干扰直接调用测试。建议：Service 字段 `migrationWorkerEnabled bool` 默认 true；测试用 `newMigrationTestService` 可设置 false 或 worker loop 只在 tick 时操作（测试短）。更好：NewService 启动；测试 helper 设 `svc.migrationWorkerOff = true` 通过 option? Simpler: worker loop started only if `cfg.Sync`? Hmm. We can add Option `WithMigrationWorker(disabled bool)`? Not necessary; tests can run quickly before ticker 2s; deterministic tests call process directly but background may race. Use `migrationWorkerDisabled` field set in test helper after NewService? Goroutine already started. Add `Option` `WithMigrationWorkerDisabled()`? Plan: add unexported Option? Existing options are func(*serviceOptions); add `WithMigrationWorkerEnabled(bool)` exported; NewService only starts if enabled default true (so tests use option? newMigrationTestService calls NewService(cfg, WithMigrationWorkerEnabled(false))). Good.
- 周期回扫（`migration_metadata_sweep.go`）：
  - `sweepIntervalScheduling`: `scheduleDueMigrationSweeps(ctx, now)`: ListActive repos；加载 campaigns；phase allowed；policy.SweepIntervalSec（默认300，<=0 用默认）；若 `mr.MetadataWatermark` 为空或解析时间早于 now-interval → 检查是否已有 pending/running sweep job? (optional) enqueue sweep job (`Kind=sweep`, ObjectType="repo", SourceKey=strconv(repoID))；运行中的不会重复 if claim? Use unique check via EnqueueSweep always; multiple sweeps harmless but could duplicate; acceptable but better repository has `HasPendingSweep(ctx, repoID) (bool,error)`. Add method in Task 2? We didn't include; add to Task 6 modification of repo or use ListByRepo filter; implement simple `HasActiveSweep` in migration job repo.
  - `applySweepJob(ctx, job)`：加载 repo pair/campaign/policy/metaSync；对所有已请求 metadata 类型执行 **full reconcile**：
    - labels/milestones/issues/comments/CRs/notes/releases：list source + target live snapshots；调用 ensure/收敛 missing/changed；删除传播：对 `migrationMappings` 中该 repo pair 对象类型集合，源 live keys 缺失且 propagateDeletes=true → 目标删除或关闭（issue/MR close；comment delete；release delete；label/milestone/protection/member? label/milestone delete? 设计删除传播重点是评论/Release/分支/标签；对 label/milestone/member 默认不删除，仅告警/gap? Design D6「评论/Release/分支/标签删除传播」；我们按对象：issue/MR → close；comment → delete；release → delete；label/milestone/protected_branch/member 删除不自动执行（warn `source_missing`）或若删除？为避免破坏，保留并 warn）。propagateDeletes=false：源缺失仅记录 warn（checks? sweep summary warnings）。
    - settings/protections/members: full reconcile via seed functions (ensure) + detect target drift overwrite.
    - 目标是只读期，target 人工旁路：if target object not in mappings and not source object → record drift warning/log (and for issues/MR could close? design says detect and warn + overwrite if mapped; extra target objects leave + warning).
    - 更新 `mr.MetadataWatermark` = now RFC3339（`UpdateFields`）；写 `MigrationRun` kind=sweep status summary（counts created/updated/deleted/warnings）；outbox topic `migration.drift` if drift warnings>0。
  - `SweepMigrationRepo(ctx, repoID uint) error` public-ish method for tests/manual: performs one sweep synchronously (used by tests and maybe shell later).
  - Delete propagation helper shared with event worker.
- Events tests:
  - Receiving webhook issue/MR/note event creates exactly one job per bound active repo; duplicate event no duplicate job; non-metadata event no job; inactive/terminal campaign no job; system note event job processes to no-op? Note event payload system unknown at enqueue; worker fetch note and skip if System.
  - Worker authoritative fetch: fake source issue updated after event; process job → target updated; source issue deleted → target closed when propagateDeletes true; comment delete; MR merged → target closed; errors requeue with attempt/next_attempt; exhausted after max attempts.
  - Scanner: insert WebhookEvent rows without enqueue; run scanMissedMigrationEvents; jobs created & watermark advanced; second scan no dup.
  - Sweep: drift repair (target manually modified → overwritten), source deleted comment/release → target removed when propagateDeletes true; propagateDeletes false → kept + warning; mapping/watermark advanced; run record.
  - Worker lifecycle: NewService with worker enabled starts and stops cleanly (maybe smoke test processOnce; avoid sleeps).
- [ ] **Step 1-4 TDD**, run `go test ./service -run 'TestMigrationEvent|TestMigrationSweep|TestMigrationWorker|TestMigrationMetadata' -count=1` + `go test ./service -count=1` PASS; commit `-m "feat: migration metadata events, durable worker and sweep with delete propagation"`.

---

## M2 收尾（由 controller 在 M3 计划完成后执行）

- 运行全部 core/sdk 测试；修复评审 findings；更新 core CHANGELOG（M2 条目放在 v0.85.0 段，待发版时由 controller 处理，不在此提前打 tag）。
- 由 M3 计划的壳层/前端/CLI/MCP 任务完成后再统一发版（SDK v1.18.0 → core v0.85.0 → 壳层 v3.37.0）。
