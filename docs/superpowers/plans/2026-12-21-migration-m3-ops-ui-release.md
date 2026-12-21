# 仓库搬迁双写 M3（壳层/前端/CLI/MCP/验收）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 完成设计 §11–§16 的 M3：壳层 API 补齐（仓库对/豁免）、前端「搬迁」页、CLI/MCP 工具与 Agent Skill、文档与 CHANGELOG、全量验收；随后由 controller 依次发布 SDK v1.18.0 → core v0.85.0 → 壳层 v3.37.0。

**Architecture:** 不新增后端领域；复用 core Service 方法 + 既有 handler/router/IDL/apidoc 模式；前端按 `frontend/src/api/*` + `views/*` + `AppSider.vue` 既有风格；CLI 按 `internal/cli/commands/histsync.go`/`domains.go` 模式；MCP 按 `internal/agent/tools` 注册模式。

**Tech Stack:** Go 1.27.5、Hertz、Vue3 + Ant Design Vue 4 + TypeScript（`npm run build:check`）、Cobra CLI、MCP tools Registry。

**Spec:** `docs/design/migration-dual-write-design.md`（§11–§15）

## Global Constraints

- 依赖顺序：M2（core 元数据引擎）已完成；壳层开发期用本地 `go.work`；发布前由 controller 升 core/sdk 真实 tag。
- 错误用 `github.com/oekit/pkg/errors`；business validation 在 core 用 `migrationInvalid`；handler 不吞错。
- 壳层共享工作树：只触碰任务文件；`M internal/runwatch/watcher.go` 属其它会话，禁止 add/stage/commit；提交只用 `scripts/release-commit.sh <msg-file> <paths...>`；禁止 push/tag（controller 统一发版）。
- API 契约：改 `idl/*.thrift` 后跑 `make apidoc`，`go test ./internal/pkg/swagger -run 'TestOpenAPI|TestContract' -count=1` 必须过；双份 openapi 同步。
- 前端：不新增重型依赖；沿用 Ant Design Vue 4 与现有 tokens/布局；`cd frontend && npm run build:check` 必须过（node_modules 已存在则直接用；缺则说明）。
- 所有元数据功能须在 UI/CLI/MCP 可达；M1/M2 边界已在文档/CHANGELOG 诚实声明（未实现项不得宣称）。
- 每 Task TDD 或先失败契约测试再实现；聚焦测试 + 相关包 PASS；gofmt/vet 干净；提交前 `git show --stat HEAD` 核对文件边界。

---

### Task 1: 壳层 API 补齐（仓库对列表、豁免）+ core 读取方法

**Files (core):** Modify `service/migration_service.go`（新增 `ListMigrationRepos(ctx, campaignID uint) ([]*model.MigrationRepo, error)`）
**Files (shell):** Create `biz/handler/git_sync/migration_extra.go`（或追加到 migration.go）；Modify `idl/migration.thrift`, `biz/router/custom.go`, `internal/corebridge/corebridge.go`（如需类型别名）, `docs/openapi.json`, `internal/pkg/swagger/openapi.json`
**Test:** `internal/pkg/swagger` 契约测试 + `biz/handler/git_sync` 现有测试；core `service/migration_service_test.go` 增 ListMigrationRepos

**Interfaces:**
- Core：`ListMigrationRepos(ctx, campaignID uint) ([]*model.MigrationRepo, error)`（复用 `s.migrationRepos.ListByCampaign`，项目归属由壳层校验）。
- Shell 新端点（路径与 IDL 完全一致）：
  - `GET /api/v1/migration/repos?campaign_id=` → `ListMigrationRepos`（读权限：`RequireProject ActionRead`）。
  - `GET /api/v1/migration/waivers?repo_id=` → `ListMigrationWaivers`（读权限：先取 MigrationRepo → 所属 campaign 项目校验；core 需增加 `GetMigrationRepo(ctx, repoID uint) (*model.MigrationRepo, error)`）。
  - `POST /api/v1/migration/waiver`（JSON `{repo_id, category, key, reason}`）→ `AddMigrationWaiver`（`ProjectWriteGuard` + campaign 项目写权限校验 + `recordAuditDetail`）。
  - `POST /api/v1/migration/waiver/delete`（JSON `{repo_id, category, key}`）→ `DeleteMigrationWaiver`（写权限 + 审计）。
- IDL 增对应 Req/Resp struct 与 service 方法；`make apidoc` 后双份 openapi 同步。
- [ ] 写失败契约/单测（core List/Get 方法、swagger 契约缺 4 条路径）→ 实现（core 增加 `GetMigrationRepo`/`ListMigrationRepos`；shell handlers 校验必填字段、项目权限、审计）→ `go test ./internal/pkg/swagger -run 'TestOpenAPI|TestContract' -count=1`、`go test ./biz/handler/git_sync -count=1`、`go build ./...` PASS → 提交（两个 repo 分别 commit）。

---

### Task 2: 前端「搬迁」页

**Files:**
- Create: `frontend/src/api/migration.ts`
- Create: `frontend/src/views/migration/MigrationList.vue`, `frontend/src/views/migration/MigrationDetail.vue`
- Modify: `frontend/src/router/index.ts`（`/migration` → `MigrationList`，`/migration/:id` → `MigrationDetail`，title「仓库搬迁」）
- Modify: `frontend/src/components/layout/AppSider.vue`（管理分组加入「仓库搬迁」入口，icon 用已装 `@ant-design/icons-vue`）
- Modify: `frontend/src/components/layout/AppHeader.vue`（路径标题映射 `/migration` → 仓库搬迁）

**Behavior:**
- `api/migration.ts`：`MigrationCampaign`/`MigrationRepo`/`MigrationRun`/`ParityReport`/`MigrationWaiver` 类型 + 全部接口封装（list/get/create/update/addRepo/repos/prepare/verify/cutover/rollback/runs/parity/waivers/waiverAdd/waiverDelete），统一走 `http`（与 `mirror.ts` 一致）。
- 列表页：卡片/表格展示活动（名称、key、项目、源/目标平台、phase 徽标、创建时间）；「新建搬迁」弹窗（name/description/source_platform_id/target_platform_id/callback_url/metadata_types 多选：label,milestone,issue,issue_comment,pull_request,cr_comment,release,wiki_page,protected_branch,member,setting；平台下拉复用 `api/platform.ts` 或现有 `listPlatforms`）；行操作进入详情。
- 详情页：活动信息与 phase；「仓库对」表（source/target/state/target_writable/last_error/parity 状态）+ 添加仓库对弹窗（source_repo_key 取自 repos API，target_owner/target_name）；动作按钮：准备(prepare)、校验(verify)、切换(cutover，二次确认说明冻结源仓)、回滚(rollback 填原因，二次确认)；「一致性报告」区块：读取每仓 parity（`GET /api/v1/migration/parity?repo_id=`）展示 blocking/warnings/unsupported/checks（表/标签），并展示豁免列表 + 「豁免阻塞项」弹窗（选 blocking 检查项填入 category/key/reason，调用 waiver API；mapping/iid/refs 类前端提示不可豁免或由后端拒绝）；「执行记录」表（runs API 展示 kind/status/时间/错误/summary）。操作后刷新数据并 `notifySuccess/notifyError`（参照现有页面）。
- 权限：项目 readonly 隐藏/禁用写按钮（可用 authStore.canWrite 或页面简单提示；后端权威校验）。
- 验证：`cd frontend && npm run build:check` 通过（vue-tsc + vite build）；无运行时 console 报错（静态检查即可）。
- 提交：`scripts/release-commit.sh` 仅以上前端文件。

---

### Task 3: CLI 命令组 + Agent Skill 文档

**Files:**
- Create: `internal/cli/commands/migration.go`（命令组 `migration`）
- Modify: `internal/cli/commands/root.go`（注册 `newMigrationCmd()`）
- Modify: `skills/README.md`、`skills/gitferry-shared/SKILL.md` 如需要（索引/通用约定）
- Create: `skills/gitferry-migration/SKILL.md`

**Commands（沿用 histsync/domains 的 client.Get/Post 与 output 风格；写操作标注 `(写)`/`(危险)`、支持 `--json` 全局输出由 CLI 层统一）：**
- `+list` → GET `/api/v1/migrations`
- `+get --id` → GET `/api/v1/migration?id=`
- `+create --name --description --source-platform-id --target-platform-id --callback-url --metadata-types` → POST `/api/v1/migration/create`
- `+add-repo --campaign-id --source-repo-key --target-owner --target-name` → POST `/api/v1/migration/repo/add`
- `+repos --campaign-id` → GET `/api/v1/migration/repos`
- `+prepare --campaign-id` / `+verify --campaign-id` / `+cutover --campaign-id` / `+rollback --campaign-id --reason` → 对应 POST
- `+runs --campaign-id [--repo-id]` → GET `/api/v1/migration/runs`
- `+parity --repo-id` → GET `/api/v1/migration/parity`
- `+waivers --repo-id` / `+waiver-add --repo-id --category --key --reason` / `+waiver-delete --repo-id --category --key`
- 参数缺失本地报错（不给服务端发畸形请求）；flag 用 pflag 并遵循 histsync 的 allowlist 风格（若更简单可沿用 domains.go 风格，确保 `gitferry migration --help` 输出完整）。
- 测试：`internal/cli/commands/migration_test.go` 用临时 HTTP test server 或 mock client 断言路径/方法/请求体/缺参报错（参照 `histsync_test.go`/`batch_test.go` 现有模式）。
- Skill 文档：`skills/gitferry-migration/SKILL.md` 描述搬迁工作流（建活动→加仓库对→prepare→观察双写/回扫→verify→cutover/rollback、phase 语义、M1/M2 边界与保真声明、示例 CLI/API），并更新 `skills/README.md` 表；若 `skills/` 有校验测试则通过。
- 验证：`go test ./internal/cli/... -count=1`、`go build ./...`；如 `internal/cli/commands/schema.go` 有工具索引/测试需同步则更新。

---

### Task 4: MCP 工具（搬迁域）

**Files:**
- Create: `internal/agent/tools/migration.go`（及 `migration_test.go`）
- Modify: `internal/agent/tools/tools.go` 或 Registry 装配处（按现有 domain 工具注册模式；更新 `TestRegistry_AllToolsRegistered` 的期望集合）
- Modify: 相关 skill/文档如列出工具清单（`biz/handler/git_sync/ai_service.go` 无需改动若自动注册）

**Tools（命名/权限/确认遵循现有 tools 约定；危险操作需 confirm 或 Tool 层 `danger` 标记参考 `danger.go`）：**
- `migration_list`（读）：列活动（project_id/分页参数可选）
- `migration_get`（读）：活动详情 + repo 列表 + 最近 runs/parity 摘要
- `migration_create`（写）：创建活动（project_id/name/description/source_platform_id/target_platform_id/callback_url/metadata_types/seed_strategy）
- `migration_add_repo`（写）：添加仓库对
- `migration_prepare` / `migration_verify`（写/长操作）：调 core（注意长耗时与上下文；返回报告）
- `migration_cutover`（危险，需显式确认语义参考 danger.go）与 `migration_rollback`（写）
- `migration_parity`（读）：仓库对 parity 报告
- `migration_waiver_add`（写）/ `migration_waiver_list`（读）
- 测试：工具注册、schema、简单内存 fake/真实 sqlite Service 调用、权限/项目作用域（参考 `project_scope_test.go`、`ops_test.go`）；更新工具清单测试。
- 验证：`go test ./internal/agent/tools/... -count=1`、`go build ./...`；提交仅相关文件。

---

### Task 5: 文档、CHANGELOG 与全量验收

**Files:**
- Modify: `ARCHITECTURE.md`（核心功能/Service 域/表清单/目录结构补 migration 域与表）
- Modify: `docs/design/migration-dual-write-design.md`（状态行 `M1 已实现（待发版）` → `M2/M3 已实现（待发版）`；实现偏差注记如成员映射策略、Wiki/LFS 实际范围、MCP/CLI/前端落点）
- Modify: `docs/design/README.md`（状态同步）
- Modify: `git-ferry-core/CHANGELOG.md`（新增 `## [v0.85.0] - 2026-12-21` 段：M2 元数据双写种子/事件/回扫/删除传播/Parity/豁免/cutover 角色恢复/outbox/worker/schema v27）
- Modify: `git-ferry/CHANGELOG.md`（新增 `## [v3.37.0] - 2026-12-21` 段：搬迁 M2/M3 API、前端页、CLI/MCP/Skills、docs）
- Modify: `go-git-platform/CHANGELOG.md`（确认 Task1 已写 v1.18.0 段；无新增则不改）
- 验收：core `go test ./... -count=1`（默认 go.work，或发布后用 GOWORK=off）；shell `go test ./... -count=1` + `cd frontend && npm run build:check`；swagger 契约；gofmt/vet；sklills/文档一致性自检。
- 手写验收（记录结果到 CHANGELOG/交付说明；无真实双 GitLab 实例时注明未实测）：用 fake 全链路集成测试（prepare→event→verify→cutover→目标只读/角色恢复）覆盖可替代；若本机具备可达 GitLab 测试环境可跑真实 E2E，否则如实声明。
- 提交：shell `scripts/release-commit.sh`；core 仅 CHANGELOG commit；文档状态更新同一 shell 提交（路径限定）。
