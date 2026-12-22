# 仓库搬迁双写：跨实例 GitLab 迁移设计

> 2026-12-22 · 状态：M1/M2/M3 已发布（SDK v1.20.0 / core v0.87.1 / 壳 v3.39.1）
> 形态：git-ferry 新增「搬迁活动（Migration）」编排域 —— git-ferry-core 扩展 + 壳层 API/前端/CLI
> 首期场景：GitLab 跨实例搬迁（旧实例 → 新实例），旧仓唯一可写、新仓只读跟随
> 发布链路（已发布）：`go-git-platform v1.20.0` → `git-ferry-core v0.87.1` → `git-ferry v3.39.1`

---

## 0. 一句话概括

在现有同步/元数据/对账能力之上新增一层**搬迁活动编排域**：把「旧仓 → 新仓」的种子搬运、
双写期实时复制、一致性校验、冻结切换与回滚组织成一条可审计的阶段状态机；实际搬运继续复用
`SyncTask`、`WebhookRule`、`MigrateRepoMetadata`/`MigrationMapping`、对账与执行队列，**不新建执行引擎**。

---

## 1. 背景与目标

### 1.1 场景

GitLab 跨实例搬迁（例如旧自建 GitLab → 新自建 GitLab）。搬迁不可能一夜完成：
过渡期内开发仍在旧仓推送/开 MR/改 Issue，需要：

- 旧仓继续是唯一写入入口，新仓跟随且**人工不可写**；
- Git 引用（分支、标签、LFS、子模块、Wiki git 仓）近实时同步到新仓；
- 平台元数据（Issue/评论、MR/评审评论、Release/Tag、Wiki、仓库设置与权限）先全量种子、再增量双写；
- 切换前有一致性门禁，切换可回滚，全过程留审计。

### 1.2 目标

1. **G1 单向双写**：旧仓唯一可写，新仓只读跟随；所有复制方向固定为旧 → 新。
2. **G2 Git 双写**：分支/标签/LFS/子模块/Wiki 引用与旧仓保持一致。
3. **G3 元数据双写**：Issue+评论、MR+评审评论、Release/Tag、Wiki、仓库设置/权限全量种子 + 增量收敛。
4. **G4 阶段状态机**：`prepare → dual_write → verifying → cutover → completed / rolled_back / failed`，
   每个阶段有明确准入条件与可重入语义。
5. **G5 切换门禁**：cutover 前必须通过一致性校验（refs SHA、元数据映射全收敛、无 pending/failed、目标无旁路写入）。
6. **G6 先单仓后批量**：单仓库对先跑通；同一活动可挂多个仓库对并给出逐仓状态。

### 1.3 非目标（首期明确不做）

- 新旧双向双写，或切换后旧仓反向跟随；
- 通用任意平台组合（设计保留适配层，首期只实现 GitLab 跨实例）；
- CI/CD 变量、Runner、Pipeline 历史、Container Registry、Package Registry、Snippet、Epic 的迁移；
- 用户/权限的逐人实时等价双写（只做映射收敛 + 差异报告）；
- 零停机切换（cutover 接受短暂冻结窗口，见 §2）；
- 把 `MirrorChannel`（身份镜像）或 `HistoryChannel`（双树历史内容同步）改造成搬迁通道。

---

## 2. 已确认决策（2026-12-21）

| # | 决策 | 取值 |
|---|---|---|
| D1 | 双写形态 | Git 引用 + 平台元数据都双写 |
| D2 | 写入方向 | 旧仓唯一可写，新仓只读跟随（单向） |
| D3 | 平台与拓扑 | GitLab → GitLab；**首期跨实例**（同实例换 group 后续可作为种子变体） |
| D4 | 落地节奏 | 先单个具体仓库对跑通，再批量/通用化 |
| D5 | 切换冻结窗口 | **可接受**：cutover 时短暂冻结旧仓（归档）做最终追平与门禁 |
| D6 | 删除传播 | 默认**跟随源仓**（评论/Release/分支/标签删除传播到目标），可配关闭；目标侧人工改动由对账发现并告警 |
| D7 | 权限双写 | 不做逐人实时等价；prepare 按 `member_map` 收敛，双写期目标成员强制只读，cutover 时按映射恢复角色；变更由回扫对比告警 |
| D8 | 种子策略 | 首期默认 `api_replay`（确定性强、身份映射完整）；`gitlab_native_import`（原生导出导入）作为可插拔加速器，preflight 实测可用时再启用 |
| D9 | 不支持项口径 | 所有未覆盖/降级能力必须进入报告（`unsupported`/`degraded`），不静默 |

---

## 3. 与既有模块的边界

| 已有能力 | 搬迁域怎么用 | 边界 |
|---|---|---|
| `SyncTask` / `executor` | Git 双写执行载体：活动自动创建并托管任务（`SyncMode=all`、tags/LFS/submodules/wiki/prune） | 任务 key 记在 `MigrationRepo.SyncTaskKey`；活动终态时禁用任务、保留历史；不改造执行器 |
| `WebhookRule` / `ReceiveWebhook` / `WebhookEvent` | push/branch/tag 事件触发 Git 同步；issue/MR/note 事件作为元数据增量触发信号 | 元数据应用状态**不写进** `WebhookEvent` 状态机；新增独立作业表 `migration_event_jobs` |
| 执行队列/租约/重试/outbox | Git 同步沿用现有队列可靠性；元数据作业复用同一套认领/租约/退避模式 | 元数据作业表独立建，不把搬迁对象塞进 `sync_runs` |
| `MigrateRepoMetadata` / `MigrationMapping` | 种子阶段重放对象；双写阶段做身份映射与幂等收敛 | 扩展对象类型与字段（§5.5），保留旧一次性迁移行为兼容 |
| `ReconcileRecord` / outbox | 现有分支级对账用于日常漂移告警；搬迁域在 verifying/cutover 做**全局** Parity | Parity 汇聚到 `MigrationRepo.Parity` 与 `MigrationRun`，不替代日常对账 |
| `MirrorChannel` / `HistoryChannel` | 不使用 | 语义分别是身份镜像与双树内容同步，与搬迁双写不重叠 |
| GitLab 原生 export/import | 可选种子加速器（`seed_strategy`） | 首期不依赖；SDK 目前无 GitLab 导出导入接口 |

---

## 4. 总体架构

```
          ┌──────────────────────────── git-ferry 壳 ────────────────────────────┐
          │ IDL/hz API · 前端「搬迁」页 · CLI/MCP · RBAC/项目鉴权 · 审计包装        │
          └───────────────────────────────┬───────────────────────────────────────┘
                                          │ Service 方法
          ┌───────────────────────────────▼───────────────────────────────────────┐
          │                  git-ferry-core · migration 编排域                     │
          │  MigrationService：阶段状态机 / 预检 / 种子 / 门禁 / 切换 / 回滚         │
          │  migration 包：元数据翻译器、Parity 评估器、GitLab 适配（replay/回扫）   │
          └───┬───────────────┬──────────────────┬──────────────────┬─────────────┘
              │               │                  │                  │
        SyncTask/executor  WebhookReceiver   MigrationEventJob   Reconcile/审计
        （Git 双写执行）    （事件落库/触发）  （元数据增量队列）    （门禁/留痕）
              │               │                  │
              └───────────────┴──────────┬───────┴──────────────┘
                                         ▼
                              go-git-platform SDK（GitLab 适配）
                                         ▼
                          旧 GitLab 实例  ──copy──▶  新 GitLab 实例
```

**核心原则**

1. **编排不引擎化**：不新增队列/租约/重试/锁实现；Git 同步走 `SyncTask`，元数据作业按现有队列模式建独立小表。
2. **事件只作触发信号**：收到 issue/MR/note 事件后，**按源对象编号回查源仓权威快照**再收敛目标，
   不信任载荷字段完整性，也天然吸收乱序与重复。
3. **映射先行**：任何目标对象创建前先写 `pending` 映射，创建后回填目标键；崩溃后按映射续跑，不重复创建。
4. **源胜**：单向双写下冲突裁决只有「以源为准」；目标侧旁路改动会被覆盖并记告警。
5. **不静默降级**：无法表达的能力（draft、approved、附件、inline 评审定位等）进报告的降级/不支持清单。
6. **单一依赖**：核心库对平台的访问一律经 `go-git-platform` SDK，不直接发原始 REST（SDK 缺口见 §12）。

---

## 5. 数据模型

### 5.1 `MigrationCampaign`（表 `migration_campaigns`）

| 字段 | 说明 |
|---|---|
| `ID` / `ProjectID` | 主键；资源归属项目（沿用 E2 项目作用域） |
| `Key` | 唯一可读 key（用于 API/审计定位） |
| `Name` / `Description` | 展示信息 |
| `SourcePlatformID` / `TargetPlatformID` | 平台凭据引用（preflight 校验两侧均为 GitLab；首期要求不同实例） |
| `Phase` | `prepare / dual_write / verifying / cutover / completed / rolled_back / failed` |
| `Policy` | JSON：`metadata_types`、`seed_strategy`、`propagate_deletes`、`sweep_interval_sec`、`force_push_policy`、`allow_waivers`、`member_map`（源用户名 → 目标用户名）、`callback_url`（源仓 webhook 回调地址，prepare 必需） |
| `CreatedBy` / `StartedAt` / `CompletedAt` | 审计与进度 |

`Policy` 在进入 `dual_write` 后不可修改（仅允许改名称/描述）；要改策略需回退重开新活动，避免执行中语义漂移。

### 5.2 `MigrationRepo`（表 `migration_repos`）

| 字段 | 说明 |
|---|---|
| `ID` / `CampaignID` | 所属活动；`(campaign_id, source_repo_key)` 唯一 |
| `SourceRepoKey` / `TargetRepoKey` | 两侧 `Repo` 记录 key（目标仓在 prepare 自动创建或校验为空仓后绑定） |
| `TargetOwner` / `TargetName` | 目标命名空间与仓库路径（添加仓库对时指定，prepare 据此建仓） |
| `State` | 逐仓状态：`pending / preparing / dual_write / verifying / cutover / completed / rolled_back / failed` |
| `SyncTaskKey` | 自动创建的 Git 双写任务 key |
| `WikiSyncTaskKey` | Wiki git 仓同步任务 key（存在 wiki 时） |
| `SourceWebhookID` | 源仓迁移 webhook 的平台侧 ID（清理时删除） |
| `SeedStrategyUsed` | 实际使用的种子策略（`api_replay` / `gitlab_native_import`） |
| `MetadataWatermark` | 各对象类型的增量水位 JSON（最近成功回扫时间/标识） |
| `Parity` / `ParityCheckedAt` | 最近一次 Parity 报告 JSON 与时间 |
| `TargetWritable` | 目标是否已解除只读（cutover 成功后置 true） |
| `SourceFrozenAt` | 旧仓归档冻结时间 |
| `LastError` | 最近失败原因（观测与重试诊断） |

### 5.3 `MigrationRun`（表 `migration_runs`）

一次活动级/仓库级动作记录：`CampaignID`、`RepoID`（0=活动级）、`Kind`
（`preflight / seed / seed_git / seed_meta / event_apply / sweep / verify / cutover / rollback / cleanup`）、
`Trigger`、`Status`（`pending/running/success/failed`）、`Summary`（JSON 报告/计数）、`Error`、
`StartedAt` / `FinishedAt` / `DurationMs`。历史执行记录按保留策略清理，终态摘要长期保留供审计。

### 5.4 `MigrationEventJob`（表 `migration_event_jobs`）

元数据增量应用的持久作业队列：

| 字段 | 说明 |
|---|---|
| `ID` / `CampaignID` / `RepoID` | 归属 |
| `EventID` | 关联 `webhook_events.id`；周期回扫生成的作业为 NULL |
| `Kind` | `event` / `sweep` / `seed_retry` |
| `ObjectType` / `SourceKey` | 待应用对象（如 `issue` + `"42"`） |
| `Status` | `pending / running / succeeded / failed / exhausted` |
| `Attempt` / `NextAttemptAt` / `LeaseUntil` / `Owner` | 重试与多副本认领（与现有队列同样的 CAS/租约语义） |
| `LastError` | 最近失败原因 |

唯一约束 `(repo_id, event_id)`（`event_id` 非空时）保证同一事件只入队一次；事件入队有两条互补路径：
接收 webhook 后的快速入队 + 定期扫描 `webhook_events` 补齐（消除「事件已落库但入队失败」的丢事件窗口）。

### 5.5 `MigrationMapping` 扩展（表 `migration_mappings`）

保留现有唯一键 `(source_platform, source_repo, object_type, source_number)` 与 `pending → migrated/converged/failed`
状态语义，做如下扩展：

- 新增 `CampaignID`（索引，可空/0 兼容旧一次性迁移数据）；
- `SourceNumber` / `TargetNumber` 由 `varchar(64)` 扩到 `varchar(255)`，并**通用化**为对象键：
  Issue/MR 编号、评论 ID、Release 的 tag 名、Wiki 的 slug、Label 名、Milestone 标题、保护分支模式、成员用户名；
- 对象类型常量新增：
  `issue_comment`、`cr_comment`、`release`、`wiki_page`、`label`、`milestone`、`protected_branch`、`member`；
  既有 `issue`、`pull_request` 不变；
- 继续使用 `SourceUpdatedAt`（水位）与 `ContentFingerprint`（收敛判据），不新增字段名。

项目设置（description/default_branch/visibility 等）不建对象映射，直接在 Parity 中对比收敛；
成员映射使用 `Policy.member_map` 与 `member` 映射行双轨（映射行记录已迁移状态与目标用户名）。

### 5.6 Schema 迁移

`model/migrate.go` 追加 **Version 25**：建 `migration_campaigns`、`migration_repos`、`migration_runs`、
`migration_event_jobs` 四张表，`migration_mappings` 增列 `campaign_id` 并扩宽 `source_number`/`target_number`；
四张新模型登记进 `allModels`，并补 `migrate_v25_test.go`（含旧库升级与重复执行幂等）。

---

## 6. 阶段状态机

### 6.1 状态与转换

```
prepare ──(全部仓库预检+种子成功)──▶ dual_write ──(Verify 通过)──▶ verifying
                                      ▲                              │
                                      │                              ├─(Verify 失败)──▶ dual_write
                                      └────(自动回滚成功)──── cutover ◀──(Cutover 确认)
                                                                     │
                                                                     ├─(全部成功)──▶ completed
                                                                     └─(回滚失败/人工中止)──▶ rolled_back / failed
```

- 允许动作按活动 `Phase` 判定：`prepare` 可加仓库对/重试 prepare；`dual_write` 可 verify/rollback；
  `verifying` 可 verify/cutover/rollback；`cutover` 仅允许回滚；`completed/rolled_back/failed` 只读。
- 活动 `Phase` 是各仓库对状态的聚合：所有未豁免仓库对达到同一阶段才推进；
  单仓失败不阻塞其他仓继续双写，但阻塞活动进入 `verifying/cutover`，报告中逐仓列出。
- 每次阶段转换写 `MigrationRun` 与操作审计；转换条件不满足时返回明确错误，不做隐式跳转。

### 6.2 `prepare`

1. **预检（fail-closed，全部写入 `MigrationRun.Summary`）**：
   - 两侧平台均为 GitLab 且实例不同；凭据可读源、可写目标（repo/issue/MR/note/release 权限）；
   - 源仓存在且可读；目标命名空间存在、目标路径可用（或目标仓已存在且为空仓，否则拒绝覆盖）；
   - 源仓盘点：分支/tag/提交数/体积/LFS 存在性/子模块/仓库 wiki 是否存在；
     labels、milestones、issues、MRs、release、成员、保护分支、项目设置的数量快照；
   - 源仓 webhook 配置可用（回调地址已配置；未配置时给出阻塞错误，避免建出收不到事件的双写）；
   - 种子策略探测：默认 `api_replay`；若配置了 `gitlab_native_import` 则实测导出/导入接口与权限，不可用明确退回并记录；
   - 源仓存在未支持的 CI/Runner/Registry 等内容时记入 `unsupported` 提示（不阻塞）。
2. **目标仓准备**：创建目标仓（或绑定已存在的空仓），写目标 `Repo` 记录与项目归属；
   初始化为只读：按源仓协作者（`member_map` 可选，缺省同名兜底）在目标侧添加/设为 `read`
   只读；cutover 时按源仓当前成员权限与 `member` 映射恢复角色（不记录 prepare 时原始成员快照）。
3. **Git 种子**：创建并运行托管 `SyncTask`（`SyncMode=all`、`* → *`、tags/LFS/submodules/prune/force=allow`），
   等待所有 refs 推送完成；存在 wiki 时另建 wiki 同步任务。
4. **元数据种子**（`api_replay`，按依赖顺序，全部走 `MigrationMapping` pending 模式）：
   `labels → milestones → issues + 评论 → MRs + 评论/评审 → releases → 项目设置/保护分支/成员 → wiki 校验`。
   Issue 与 MR 按源 IID 升序交错创建（GitLab 的 issue 与 MR 共享项目 IID 序列），
   单仓串行执行，尽力让目标 IID 与源一致（§8.6）。
5. **接线**：在源仓注册项目 webhook（事件包含 push、tag_push、issues、merge_requests、note），
   记录 `WebhookID`/`WebhookSecret`；创建触发 Git 同步的 `WebhookRule`（`eventType="push,branch.*,tag.*"`）；
   元数据事件走 `MigrationEventJob` 入队。
6. 种子完成且自检通过后，仓库对进入 `dual_write`；全部仓库对完成则活动进入 `dual_write`。
   prepare 可重入：按映射断点续跑，已完成对象零副作用。

### 6.3 `dual_write`

- **Git**：源仓 push/branch/tag 事件触发托管 `SyncTask`；同时配置周期兜底触发（默认 10 分钟）与日常对账，
  保证 webhook 丢失时可收敛。源侧强推/分支删除/标签删除由任务策略（`GitForce`/prune/tag 删除）跟随。
- **元数据**：
  - 事件增量：`issue.*`、`cr.*`、`comment.*` 事件入 `migration_event_jobs`，由后台 worker 认领应用（§8.3）；
  - 周期回扫：默认每 300 秒按仓库对执行一次 sweep（§8.4），补齐丢失事件、删除与设置/成员变化；
  - 应用前检查活动/仓库对仍处于可写阶段（`dual_write`/`verifying`/`cutover` 冻结前），避免终态后误写。
- **目标只读**：见 §9。
- 本阶段 `Verify` 可随时执行；通过后进入 `verifying`。

### 6.4 `verifying`

- 执行一次完整 Parity（§10.1），报告落库；全部必须项通过（或人工豁免）则停在 `verifying` 等待切换。
- 期间源仓仍可写：新事件继续应用，报告标记 `stale=true`（不阻塞 cutover，但 cutover 会在冻结后强制复跑门禁）。
- 失败则活动/仓库对回到 `dual_write` 并附失败清单；修复（重试事件、补扫）后可再次 Verify。
- `verifying` 阶段允许回滚（停止双写、源仓恢复可写、目标保持只读快照）。

### 6.5 `cutover`

cutover 是持久化步骤序列（`MigrationRun` 记录每一步，进程崩溃后可从已确认步骤续跑）：

1. **冻结源仓**：调用 GitLab 归档 API 将源项目置为 archived（阻断 push、Issue/MR 编辑与新建）。
   归档失败即 fail-closed 终止，不改目标、不回滚源仓状态（重试即可）。
2. **排空与最终追平**：等待在途 Git 同步与元数据作业完成；触发一次全量 Git 同步 + 元数据 sweep 收敛；
   处理冻结瞬间尚未投递的事件（按源快照权威回查，不依赖事件到达）。
3. **最终门禁**：重跑完整 Parity，必须通过；存在未豁免失败项则中止并执行回滚。
4. **启用目标**：按成员映射恢复目标成员角色（去掉双写期只读约束），确认目标保护分支规则与源一致，
   标记 `TargetWritable=true`。
5. **收尾与完成**：删除源仓迁移 webhook、禁用托管任务（保留任务与运行历史）、写入最终报告与审计，
   仓库对/活动进入 `completed`；旧仓保持 archived 只读，不删除。
   收尾步骤失败不撤销已完成的切换（目标已可写）：活动仍标 `completed` 并记 `warnings`，
   清理动作转后台重试并通过健康度告警。

**回滚**：
- 步骤 1–3 任一失败：解冻源仓（unarchive）、重新启用 webhook、保持目标只读，活动回到 `dual_write`，
  记 `rollback` 运行记录与原因；
- 步骤 4 之后失败（部分目标已启用）：停止推进并标 `failed`，报告实际状态，由人工决定继续或手工回滚；
- 回滚本身失败（源仓解冻失败）：标 `failed` 并告警，绝不静默停留在不一致状态。

### 6.6 `completed` / `rolled_back` / `failed`

- `completed`：终态，只读；保留报告、映射、运行记录与审计。
- `rolled_back`：人工中止后的终态；源仓恢复可写、托管任务禁用、目标保留只读快照；可重新建活动再迁。
- `failed`：自动恢复失败或半切换状态，必须人工介入；UI 显式展示当前两侧状态。

---

## 7. Git 双写

托管 `SyncTask` 配置（由搬迁域创建，不作为普通任务让用户随意改；API 层标识 `managed_by`）：

| 配置项 | 取值 | 理由 |
|---|---|---|
| `SourceRepoKey` / `TargetRepoKey` | 仓库对两侧 | — |
| `SyncMode` / 分支 | `all`，`* → *` | 全部分支跟随；源是唯一写入口 |
| `GitTags` | `true` | 标签与 Release 依赖 |
| `GitLFS` | 源仓检测到 LFS 时 `true` | 需要运行环境安装 git-lfs，preflight 检查 |
| `Submodules` | `true` | 与主仓引用一致 |
| `SyncWiki` | 源仓存在 wiki 时 `true` | GitLab wiki 是独立 git 仓，走 git 同步保真 |
| `GitPushPrune` | `true` | 源删除分支时目标同步删除 |
| `ForcePushPolicy` | `allow` | 源强推（rebase 等）必须跟随；目标只读，无人工写入风险 |
| 触发 | 源仓 webhook 规则 + 周期兜底 + `reconcile` | 事件实时；兜底与对账防漏 |
| 分支/标签删除 | 由现有 push/branch.deleted/tag.deleted 事件与任务能力跟随 | 删除语义见 D6 |

- **Wiki 双写**：首期按 `SyncWiki` 周期/对账驱动（GitLab 项目 webhook 对 wiki 推送不保证投递），
  Parity 以 wiki 仓 HEAD/tree SHA 为判据；若 GitLab 版本支持 `wiki_page` webhook 可升级为事件触发（§12）。
- **门禁**：分支/tag 全量 SHA 对比（§10.1），不仅检查任务配置的单分支。

---

## 8. 元数据双写

### 8.1 对象清单与保真矩阵

| 对象 | 种子（来源 → 目标） | 增量发现 | 保真边界（进报告） |
|---|---|---|---|
| Label | `ListLabels` → 创建/对齐 | 周期回扫 | 颜色/描述按 SDK 字段；与源同名标签冲突时以源为准 |
| Milestone | 标题/描述/到期日（SDK 支持字段）→ 创建/对齐 | 周期回扫 | 不支持的字段报告 |
| Issue | `CreateIssue`（标题/正文/labels/milestone/assignee 映射）；closed 状态同步 close | `issue.*` 事件 + 回扫；更新标题/正文/状态/labels/milestone | 作者与时间由目标平台重置；assigne 未映射则为空并报告；系统备注跳过 |
| Issue 评论 | `CreateIssueComment` | `comment.*`（issue note）+ 回扫；支持更新/删除 | 作者/时间重置；`system=true` 的系统备注**不复制** |
| MR | `CreateCR`（source/target 分支、标题/描述/labels）；closed 源 MR 创建后关闭；merged 源 MR 记录为 closed + 说明 | `cr.*` 事件 + 回扫；更新标题/描述/labels/状态 | 不重放合并动作（分支内容由 Git 同步保证）；合并状态语义映射见 §8.7；draft 目标创建面不支持时降级并报告；approvals/reviewers 不复制 |
| MR 评论/评审 | 普通评论 `CreateNote`；可定位的行内讨论优先 `CreateDiscussion`，否则降级普通评论 | `comment.*`（MR note）+ 回扫；`UpdateNote`/`DeleteNote` | 降级评论计数并报告；resolved/approval 状态不复制 |
| Release | 目标 tag 已由 Git 同步存在后 `CreateRelease`（tag/title/body） | 周期回扫（首期不走 webhook） | 附件（assets）不复制（SDK 无上传接口），在报告列出缺失清单；删除跟随源 |
| Wiki | Git wiki 仓同步（`SyncWiki`）或独立 wiki git 任务 | 周期 ref 回扫 + 触发同步 | 页面附件随 git 复制；不支持的 wiki 特性报告 |
| 项目设置 | `UpdateRepo`（description/default_branch/private 等 SDK 可表达字段） | 周期回扫对比 | CI/CD 变量、Runner、集成、Deploy Key 等不迁移，报告列出 |
| 保护分支 | `CreateBranchProtection`/`UpdateBranchProtection` 按 SDK 模型映射 | 周期回扫对比 | 无法表达的高级规则报告 |
| 成员 | 遍历源仓协作者（`member_map` 可选，缺省同名兜底）在目标侧添加/设为 `read`；cutover 按源仓当前角色恢复 | 周期回扫对比 | 目标查无用户（或映射为空）降级跳过并报告；不做机器人/服务账号/项目访问令牌过滤（源仓列出的全部协作者均按成员处理） |

### 8.2 种子（全量）

- 入口 `PrepareMigration`：按 §6.2 顺序执行；每一步先写 `MigrationMapping(pending)` 再调目标写接口，
  成功后回填目标编号并置 `migrated`，再按指纹比对置 `converged`。
- 旧 `MigrateRepoMetadata` 保持原行为；新增的通用对象重放器在 `migration` 包内实现，
  复用 SDK 的 `Ensure*` 幂等能力（状态/标签）与同一张 `migration_mappings`。
- 崩溃恢复：再次 Prepare 时先扫 `pending` 映射——目标侧存在则回填收敛，确不存在则重建；
  绝不因状态不明重复创建对象。
- 种子完成即记录初始水位（当前时间/最大对象更新时间），进入增量阶段。

### 8.3 增量事件应用

1. **入队**：源仓 webhook 事件落 `webhook_events` 后，针对 `issue.*` / `cr.*` / `comment.*` 生成
   `migration_event_jobs`（`(repo_id, event_id)` 唯一）；另有扫描器定期补齐漏入队的事件。
2. **认领**：worker 按现有队列模式 CAS 认领带租约的作业（多副本安全）；单仓库对**串行处理**以保持对象/IID 顺序。
3. **回查权威快照**：按事件里的源对象类型与编号调用源平台读接口（`GetIssue`、`GetIssue` 评论列表、`GetCR`、
   `ListNotes`/`ListCRComments` 等）获取最新完整状态；源对象已不存在（删除）则走删除传播（§8.5）。
4. **收敛目标**：
   - 无映射且需要创建 → pending 映射 → `CreateIssue`/`CreateCR`/`CreateIssueComment`/`CreateNote` 等 → 回填；
   - 有映射 → 按指纹差异执行 `UpdateIssue`/`CloseIssue`/`ReopenIssue`/`AddIssueLabels`/`RemoveIssueLabels`/
     `UpdateIssueComment`/`DeleteIssueComment`/`UpdateCR`/`CloseCR`/`ReopenCR`/`UpdateCRLabels`/`UpdateNote` 等；
   - 指纹一致 → 跳过（零写入，保证幂等）。
5. **失败重试**：可重试错误按退避（复用现有退避口径）重试至预算，耗尽置 `exhausted` 并在 Parity/UI 显式可见；
   不可重试错误（如平台明确拒绝无权限）直接 `failed` 并报告。
6. **系统备注与降级**：GitLab note hook 的 `object_attributes.system=true` 等平台专有字段从原始载荷识别后跳过；
   平台差异统一经 `migration` 包的翻译器处理，不散落在 service 层。

### 8.4 周期回扫（sweep）

- 每个活跃仓库对按 `Policy.sweep_interval_sec`（默认 300s）执行，跨实例用现有分布式锁保证同一时刻只有一个 sweep；
- 回扫内容：
  - 按对象类型拉取源仓全量（或 `updated_at` 水位增量的可表达部分）清单与指纹，与映射表对比：
    缺失→补建；指纹变化→收敛；源已无但映射仍是 mapped→走删除传播/关闭；
  - Release / 项目设置 / 保护分支 / 成员 / Wiki ref：低变更频率对象直接全量对比收敛；
  - 目标侧旁路检测：目标出现未映射对象或指纹与预期不符（人工改动）→ 记录 `target_drift` 告警并按源覆盖，
    除非对象是迁移机器人自身写入的。
- 回扫生成 `MigrationRun(kind=sweep)` 与计数摘要；水位只在整轮成功时推进。

### 8.5 删除传播

- 默认 `propagate_deletes=true`：
  - 源分支/标签删除：Git 任务 prune/tag 删除跟随；
  - 源 Issue/MR/评论删除：GitLab 通常不提供删除 webhook，由回扫发现源对象消失后执行目标侧关闭/删除
    （Issue/MR 优先 close 保留历史，评论执行 delete）；
  - Release 删除：目标对应 Release 删除（tag 由 Git 侧决定是否仍存在）。
- 关闭 `propagate_deletes` 时：不删除目标对象，回扫仅记录 `source_missing` 告警。

### 8.6 编号（IID）与交叉引用

- GitLab 同一项目内 Issue 与 MR 共享 IID 序列。种子按源 IID 升序交错创建，双写期单仓串行应用，
  目标是保持目标 IID == 源 IID，从而正文中的 `#123`/`!123` 交叉引用无需改写。
- Parity 显式检查 IID 对齐：所有映射行 `source_number == target_number`（评论类除外，评论用目标 ID 回填）。
- 无法对齐的情况（如源 MR 的 source branch 已删除导致无法重建同 IID MR、目标端创建失败跳号）：
  - 不猜测、不静默改号：写入报告 `iid_mismatch` 列表；
  - 该仓库对在修复或人工豁免前阻塞 cutover；
  - 交叉引用改写列为后续增强，不在首期自动执行。

### 8.7 MR 状态映射

| 源 MR 状态 | 目标动作 | 说明 |
|---|---|---|
| opened | 创建为 open（更新时保持 open） | 分支已由 Git 同步存在 |
| closed（未合并） | 创建/更新后 `CloseCR` | 保留讨论 |
| merged | 目标 MR 保持 closed，补一条镜像说明备注与指纹（记录源 merge commit SHA）；不重放合并提交 | 合并内容由 Git 同步的分支 ref 保证；若目标已包含该提交则不再操作 |

审批、Review、Assignee 等不逐项等价；报告中列出保真差异。

---

## 9. 目标只读与防回环

1. **权限侧只读**：双写期目标项目成员统一降为 Reporter（只读）；GitLab 迁移机器人使用独立高权限凭据
   （项目/组访问令牌或专用服务账号，不随成员降权受影响）；cutover 时按源仓当前成员权限与 `member` 映射恢复角色。
2. **来源侧单点消费**：只消费绑定为 `SourceRepoKey` 的仓库事件；目标仓不建迁移 webhook、不建反向任务；
   即便平台把目标写入事件投递到同一回调，因目标仓不在活跃迁移源中而被忽略。
3. **代码侧兜底**：元数据 worker 在对目标写入前检查活动状态与 `TargetWritable`；只读阶段发现目标已有旁路对象，
   记录 `target_drift` 并报告。
4. **Git 侧兜底**：Parity/对账检查 `targetAhead=0`；分支/tag SHA 与源不一致即升为阻塞项。

---

## 10. 一致性与切换门禁

### 10.1 Parity 检查项

| 类别 | 检查 |
|---|---|
| Git 引用 | 全部分支名与 SHA 一致、tag 名与指向 SHA 一致、默认分支一致；无仅目标存在分支/tag（除白名单）；LFS 存在性检查 |
| Wiki | wiki 仓 HEAD/tree 一致（存在 wiki 时） |
| Issue | 源对象全部有映射且已收敛；指纹（标题/正文/状态/labels/milestone）与目标一致；无 pending/failed |
| Issue 评论 | 源评论全部有映射且正文一致、目标无多余未映射评论 |
| MR | 全部映射、状态映射一致（含 merged→closed 规则）、标题/描述/labels 一致；无 pending/failed |
| MR 评论 | 非系统评论全部映射、正文一致；降级项计数入报告 |
| Release | 每个源 release 在目标存在且 title/body 一致；缺失附件的数量与列表 |
| Labels / Milestones | 集合与属性一致 |
| 项目设置 / 保护分支 | 可表达字段一致；未支持字段列表 |
| 成员 | 映射用户与角色一致（双写期允许只读降级，门禁检查映射完整性与可恢复性） |
| 映射完整性 | `pending=0`、`failed/exhausted=0`、无源对象缺映射、IID 对齐（§8.6） |

### 10.2 报告与豁免

- `MigrationParityReport` JSON：按类别列出 `pass/fail/warn/skip`、阻塞项清单、告警项清单、
  不支持/降级清单、生成时间与 `stale` 标记。
- `allow_waivers=true` 时允许人工对单个阻塞项豁免（必填原因与操作人），写入审计并在后续报告中保留；
  数据丢失类阻断（映射失败、refs 不一致、pending 映射）不允许豁免；
  仅保真边界类（附件缺失、未映射成员、draft 降级等）可豁免。
- Parity 结果同时写 outbox 主题（`migration.parity_passed` / `migration.parity_failed` / `migration.drift`）
  供通知渠道复用。

### 10.3 Cutover 门禁与执行

Cutover 不信任 `verifying` 阶段的旧报告：冻结源仓后**强制重新执行** §10.1 全量校验，通过才启用目标（§6.5）。

---

## 11. 接口面

### 11.1 core Service 方法（`service/migration_service.go`）

```go
CreateMigrationCampaign(ctx, req *model.CreateMigrationCampaignRequest) (*model.MigrationCampaign, error)
ListMigrationCampaigns(ctx, projectID uint, offset, limit int) ([]*model.MigrationCampaign, int64, error)
GetMigrationCampaign(ctx, id uint) (*model.MigrationCampaign, error)
UpdateMigrationCampaign(ctx, id uint, req *model.UpdateMigrationCampaignRequest) (*model.MigrationCampaign, error)
AddMigrationRepo(ctx, campaignID uint, req *model.AddMigrationRepoRequest) (*model.MigrationRepo, error)
PrepareMigration(ctx, campaignID uint) (*migration.PrepareReport, error)
VerifyMigration(ctx, campaignID uint) (*migration.ParityReport, error)
CutoverMigration(ctx, campaignID uint) (*migration.CutoverReport, error)
RollbackMigration(ctx, campaignID uint, reason string) error
ListMigrationRuns(ctx, campaignID uint, repoID uint, offset, limit int) ([]*model.MigrationRun, int64, error)
GetMigrationParity(ctx, repoID uint) (*migration.ParityReport, error)
```

- `PrepareMigration` / `VerifyMigration` / `CutoverMigration` 以可重入的后台运行执行，
  返回 run 标识/报告快照；长步骤过程中查询状态走 `ListMigrationRuns` 与 `MigrationRepo` 状态。
- 所有 mutating 方法校验活动归属项目；权限判定放壳层 RBAC（沿用现有项目/角色中间件），core 只做业务校验。

### 11.2 壳层 HTTP / IDL

新增 `idl/migration.thrift`（经 `make generate` 与 `make apidoc` 同步生成物），路径沿用现有风格：

- `GET  /api/v1/migrations`、`GET /api/v1/migration`
- `POST /api/v1/migration/create`、`POST /api/v1/migration/update`
- `POST /api/v1/migration/repo/add`
- `POST /api/v1/migration/prepare`
- `POST /api/v1/migration/verify`
- `POST /api/v1/migration/cutover`
- `POST /api/v1/migration/rollback`
- `GET  /api/v1/migration/runs`、`GET /api/v1/migration/parity`

写操作审计记真实操作人（沿用现有审计真实身份机制），记录活动 key、阶段转换、门禁结果与豁免原因。
API Key scope 与 RBAC 沿用现有项目作用域（manage 才能写，readonly 只读）。

### 11.3 前端 / CLI / MCP

- 前端新增「搬迁」页面：活动列表/创建、仓库对进度、阶段与 Parity 报告、切换/回滚确认对话框、
  不支持/降级清单与豁免入口；托管同步任务加「由搬迁活动托管」标识。
- CLI（`gitferry`）增加 `migration` 子命令组，MCP 增加对应工具；Agent Skills 按项目约定同步补文档。

---

## 12. SDK 与依赖缺口

| 缺口 | 首期处理 | 后续 |
|---|---|---|
| GitLab webhook 不解析 release / wiki / 项目设置 / 成员事件 | 周期回扫覆盖（§8.4）；只把 issue/MR/note 作为实时事件 | 在 SDK `NormalizedEvent` 增加对应事件类型后升级为实时 |
| 无 Wiki API | 走 git wiki 仓同步（`SyncWiki`/独立 wiki git 任务） | 如需 API 级页面操作再由 SDK 补 `WikiManager` |
| GitLab 原生 export/import 不在 SDK | 首期默认 `api_replay`，不依赖原生导入 | 增补 SDK 能力并经真实实例实测后启用 `gitlab_native_import` |
| Release 附件下载/上传能力不完整 | 记录缺失附件清单并报告 | SDK 补上传接口后支持 |
| MR 系统备注/行内讨论定位信息在归一化事件中缺失 | 从原始载荷解析 `system` 等平台字段；行内讨论尽量经 `CreateDiscussion` | 归一化事件补字段 |
| Issue/MR 列表无统一 `updated_after` 过滤 | 回扫按页全量对比指纹（仓库规模有界） | SDK 统一增量过滤参数 |

改动按「core 先发版 → 壳升依赖」推进；若需 SDK 改动，先在 `go-git-platform` 走其自身测试与发版流程。

---

## 13. 可观测性、审计与权限

- **指标**：活动/仓库对阶段、双写事件应用成功/失败/exhausted 数、sweep 耗时与漂移数、Parity 通过率、
  cutover 耗时与失败原因分类；沿用现有 metrics 出口。
- **审计**：阶段转换、豁免、cutover、回滚、webhook/任务创建与清理都写操作审计（真实身份 + 请求 ID），
  哈希链沿用既有实现。
- **健康度**：`exhausted` 作业、长时间未完成的 `prepare/cutover` 运行、`target_drift` 进入 OpsTodo/健康度视图。
- **权限**：活动归属 `ProjectID`；跨项目引用仓库/平台拒绝；操作受现有 RBAC 与项目授权约束。

---

## 14. 错误处理与恢复

- 所有外部调用错误用 `pkg/errors` 包装并保留平台原始错误串；业务错误用 `BizError` 在产生处定状态码。
- 崩溃恢复点：
  - 种子/事件应用：`MigrationMapping(pending)` 断点识别；
  - 事件队列：`migration_event_jobs` 租约 + CAS 认领，过期可被其他副本接管；
  - cutover：步骤幂等（已归档/已启用/已删 webhook 可检测并跳过），重启后从当前状态续跑；
  - sweep：分布式锁 + 水位只在整轮成功推进。
- Fail-closed 场景：目标只读无法建立、源 webhook 无法创建、源归档失败、回滚失败 —— 都明确报错并阻塞推进。

---

## 15. 测试与验收

### 15.1 自动化测试

- **model/migrate_v25_test.go**：新表创建、旧库升级、重复执行幂等。
- **migration 包单测**：状态机转换表、指纹计算、Parity 对比（构造源/目标快照）、IID 对齐判定、
  MR 状态映射、删除传播策略、LFS/附件等不支持项报告。
- **应用器幂等/恢复**：pending 后崩溃续跑不重复建；重复事件零写入；更新/关闭/删除收敛；
  `system` 备注过滤；降级评论计数。
- **并发**：webhook 与 sweep 同时命中同一对象（唯一映射约束 + 串行单仓）；多副本 worker 认领同作业单胜者；
  cutover 冻结与在途事件竞态（最终门禁仍一致）。
- **故障注入**：源归档 API 失败 → 中止不伤目标；回滚解冻失败 → `failed` 且告警；
  目标旁路修改 → parity `target_drift` 并覆盖/告警；webhook 丢失 → sweep 在间隔内收敛。
- **接口/契约**：IDL 生成物与 OpenAPI 一致性门禁、壳层 handler 测试、前端构建类型检查。

### 15.2 真实验收（跨实例 GitLab）

准备两个可达 GitLab 实例（测试环境），选一个包含分支/tag/Issue/MR/评论/Release/wiki/成员的测试仓：

1. 建活动 → prepare 预检与种子 → 自动进入 dual_write；
2. 在旧仓做：新提交 push、新建/关闭 Issue、评论、开 MR、合并 MR、建 Release、改 wiki；
3. 观察新仓收敛并通过 Verify；期间人为向新仓写入应被权限拒绝；
4. Cutover：旧仓归档、最终追平、门禁通过、目标可写；确认旧仓只读、新仓内容一致；
5. 回滚演练：在另一仓库对模拟 cutover 中归档失败，确认源仓恢复可写、目标仍只读、活动回 dual_write。

验收判据：上述步骤全部通过，且报告如实列出全部降级/不支持项；无重复对象、无丢失提交/元数据。

---

## 16. 实施分期

| 期 | 范围 | 产出 |
|---|---|---|
| **M1 基座与 Git 双写** | schema v25 四表 + 映射扩展；`migration` 状态机与 Service；活动/仓库对 CRUD；prepare 预检 + Git 种子/双写（SyncTask+WebhookRule+周期兜底）；Git Parity（refs）；cutover 冻结/归档/启用/回滚骨架；壳层 API/IDL | 单仓 Git 搬迁闭环可演示 |
| **M2 元数据双写** | 通用元数据重放器（labels/milestones/issues/comments/MRs/MR 评论/releases/settings/protections/members）；事件作业队列 + 回扫 worker；删除传播；MR 状态映射；元数据 Parity 与门禁/豁免；IID 对齐 | Git+元数据完整闭环 |
| **M3 壳层体验与验收** | 前端「搬迁」页、托管任务标识、CLI/MCP/Skills；outbox 通知；真实跨实例 GitLab E2E 与故障注入验收；文档/CHANGELOG/发版（core 新版本 + 壳升依赖） | 可发布、可运维 |

每期独立可测；M1 结束后即可用 API 演示 Git 双写与切换，M2 补齐元数据门禁后才允许真实切换生产仓库。

---

## 17. 风险与边界声明

- **保真不是等价**：作者/时间/权限/intent 语义由目标平台按调用身份重置；报告必须固定列出保真边界，
  用户按报告确认豁免后才能 cutover（D9）。
- **跨实例网络与回调可达性**：源 GitLab 必须能回调 git-ferry；preflight 阻塞配置缺失。
  GitLab 实例版本差异（归档 API、webhook 事件、讨论 API）通过 preflight 探测并在报告中体现。
- **目标只读依赖平台权限模型**：若目标平台无法阻止管理员直接写入，旁路改动由 Parity 检测并覆盖/告警，
  不承诺防止恶意管理员。
- **大批量仓库**：首期单仓串行语义先验证正确性；批量活动的并发度与限流策略在 M3 后按平台限额调优。
- **历史数据与审计**：完成/回滚后映射与报告保留；清理策略与现有审计保留期一致，不在首期自动删除。

---

## 18. 实现状态与偏差（2026-12-21）

> 状态：M1/M2/M3 已发布。当前发布链路：`go-git-platform v1.20.0` → `git-ferry-core v0.87.1` → `git-ferry v3.39.1`（三仓 `go.mod` 已钉最新并完成 `GOWORK=off` 校验）。

### 18.1 已交付范围

- **M1（core v0.84.0 / 壳 v3.36.0）**：schema v25 四表 + `migration_mappings` 扩展；搬迁阶段状态机与错误分类（validation / conflict / not-found）；活动/仓库对 CRUD；prepare 预检、目标建仓（空仓校验）、托管 `SyncTask`（`SyncMode=all`、tags/submodules/prune/force、10 分钟兜底 cron）、源仓 webhook + 规则接线、default_branch 对齐；Git refs Parity；verify；cutover（归档冻结 → 最终同步 → 最终门禁 → 启用目标 → 清理 webhook/规则、禁用任务）与自动/人工回滚。
- **M2（core v0.85.0）**：schema v27（`migration_waivers` 表 + `migration_repos.event_watermark` 列）+ v28（`migration_mappings` 身份唯一键加入 `campaign_id`，重迁移/跨源实例隔离）；元数据类型与依赖校验（`issue_comment` 需 `issue`、`cr_comment` 需 `pull_request`）；元数据全量种子（label / milestone / issue+评论 / MR+评论 / release / settings / protected_branch / member，`wiki_page` 走托管任务 `SyncWiki`）；事件入队（webhook 接收 hook + 扫描器按 `event_watermark` 补漏）+ 持久化 `migration_event_jobs` 队列 + worker（逐条 just-in-time 认领、`owner+attempt` 围栏、按 kind 区分租约/超时、退避重试、耗尽 `exhausted`、停机归还认领；事件作业与 sweep/cutover 按活动锁串行）；周期回扫（`SweepMigrationRepo` / `scheduleDueMigrationSweeps`，活动锁串行、删除传播、漂移 outbox）；元数据 Parity（含 issue/MR IID 对齐、`unsupported` 清单）与 `migration_waivers` 豁免；cutover 活动级两阶段启用（全部通过门禁后统一恢复成员角色再统一置可写，失败脱钩补偿回 `read`）、冻结后最终门禁前全量元数据收敛+删除传播、source-missing/exhausted 门禁；outbox 主题 `migration.parity_passed` / `migration.parity_failed` / `migration.drift`；`WithMigrationWorkerEnabled` 生命周期选项；SDK `IssueComment.System` 依赖（v1.18.0）。
- **M3（壳 v3.37.0）**：壳层补齐 `GET /api/v1/migration/repos`、`GET /api/v1/migration/waivers`、`POST /api/v1/migration/waiver`、`POST /api/v1/migration/waiver/delete`（IDL/OpenAPI 同步、项目作用域读/写鉴权与审计）；前端「仓库搬迁」列表/详情页（新建活动、仓库对、prepare/verify/cutover/rollback、Parity 报告、豁免、执行记录）；CLI `gitferry migration` 命令组 14 子命令（写/危险确认门、flag allowlist、缺参本地校验）；MCP/AI 11 个 `migration_*` 工具（4 只读 + 7 危险）；Agent Skill `gitferry-migration`；文档与 CHANGELOG。

### 18.2 保真边界与实际偏差

以下为按代码核对后的**实际口径**；与上文早期设计描述不一致处以本节为准。未覆盖/降级能力均通过 `degraded` / `unsupported` / `warnings` 显式呈现，不静默。

| 主题 | 实际实现 |
|---|---|
| 系统备注 | `IssueComment.System` 仅 GitLab adapter 从 `Note.System` 填充（SDK v1.18.0），其他平台恒 `false`；源侧系统评论/备注跳过、note webhook `object_attributes.system=true` 不入队、目标侧系统评论不参与「多余评论」判定；跳过数量汇入 `unsupported/system_notes` 警告。 |
| MR 保真 | 源 `merged` 映射为目标 `closed` 并补一条幂等镜像说明 `Mirrored from source merged MR !<iid> (<head sha>)`，不重放合并动作；draft 源 MR 以非草稿创建/收敛并记 `unsupported/draft/<iid>`；approvals / reviewers / assignees 不复制；MR 评论统一走普通 note（`CreateCRNote` / `UpdateCRNote` / `DeleteCRNote`），不保留行内讨论定位与 resolved 状态。 |
| Release | tag / title / body / draft / prerelease 对齐；release assets 不复制（seed 记 degraded，Parity 报 `unsupported/release_assets/<tag>` 及数量）；源 release 删除按 `propagate_deletes` 传播。 |
| 成员 | 双写期遍历 `ListCollaborators` 返回的源仓全部协作者（`policy.member_map` 可选，缺省同名兜底），在目标侧设为 `read`（既有非 `read` 角色先移除再按 `read` 添加）；目标平台查无此用户或映射为空时降级跳过、不留失败映射；cutover 仅按已收敛的 `member` 映射恢复角色，且角色取**源仓当前权限**（不是 prepare 时快照）；映射成员已不在目标协作者中则拒绝部分恢复并回滚（fail-closed），恢复中途失败会确定性补偿回 `read`。**不做机器人/服务账号/项目访问令牌过滤**：源仓列出的全部协作者（含 service account / bot / 项目成员）均按成员处理（双写期设 `read`、cutover 按源当前权限恢复）。Issue assignee 仅按 `member_map` 或目标同名成员映射，未命中省略并记 degraded。 |
| Wiki | `wiki_page` 仅将托管 `SyncTask.SyncWiki` 置 `true`（Wiki git 仓走现有 Git 同步），不调用平台 Wiki API；Parity 只检查托管任务 `SyncWiki` 配置，逐页/分支引用 diff 未实现，固定输出 `unsupported/wiki/refs` 警告。 |
| LFS / 子模块 | 托管 `SyncTask` 启用 tags / submodules / prune / force，但 **M2 未实现源仓 LFS 自动探测与 `GitLFS` 开启**（任务 `GitLFS` 保持默认 false，preflight 也未探测 LFS 存在性）；需要 LFS 的仓库上线前须另行评估/手工处理。 |
| 分支保护 / 设置 | 仅对齐 SDK 可表达字段（保护分支指纹覆盖 branch/rule name、required approving reviews、required status checks/contexts、force push/deletion、push whitelist、signed commits、protected file patterns、code owner/admin 等字段；项目设置仅 description / default_branch / private）；源 description 为空时无法清空目标非空 description（seed 记 degraded，Parity 按精确值比较会如实报 fail）；CI/CD 变量、Runner、Deploy Key 等按非目标不迁移。 |
| 删除传播 | `propagate_deletes=true`：源 issue/MR 消失时目标关闭（保留历史）、评论/备注与 release 删除；`label` / `milestone` / `protected_branch` / `member` 不做删除传播，仅回扫告警 `source_missing`。`propagate_deletes=false` 时仅告警 `source_missing`。 |
| 豁免 | 仅 `fail → warn`（`detail` 前缀 `waived: <reason>;`），检查 key 带 `<source_repo_key>:` 前缀；`mapping` / `iid` / `refs` 类别永远不可豁免（登记拒绝，应用时防御性跳过）。`policy.allow_waivers` 已建模并展示，但登记/应用路径当前未强制该开关（默认 `true`）。 |
| Outbox | `migration.parity_passed` / `migration.parity_failed` / `migration.drift` 仅落 `outbox_events`（`TaskKey="migration:<campaign_key>"`、`RunID=0`）；core outbox 分发器尚无迁移主题分支、壳层通知渠道未接线，事件行保留待后续消费者接入。sweep 仅在 drift `warnings > 0` 时发 `migration.drift`，degraded 说明单独计数不触发漂移事件。 |
| 目标 IID | Parity 对 issue/MR 映射行做源/目标编号数值相等检查（类别 `iid`，不可豁免），不一致阻塞 cutover；不自动改写交叉引用。 |
| 目标漂移告警 | sweep 对已映射对象（label / milestone / issue / issue_comment / pull_request / cr_comment / release / protected_branch / member）在「源未变化但目标指纹/内容偏离」时产出 `target_drift <type>/<key>: ...` 告警并触发 `migration.drift` outbox，随后按源修复；删除传播/目标多余评论或备注继续产出 `target_drift`/`source_missing` 告警。项目设置（setting）普通字段漂移仍按源直接修复并计数，暂不单独产出告警行。 |
| 托管任务标识 | 仓库对记录 `sync_task_key` 并在前端详情展示；任务列表页「由搬迁活动托管」标识未实现（无 `managed_by` 字段）。 |
| 真实 E2E | 本环境无真实双 GitLab 实例，未执行真实跨实例 E2E 与故障注入；全链路由 fake 平台/metadata 自动化测试覆盖（prepare/种子 → verify → cutover/成员角色恢复 → 回滚，以及事件/回扫/worker/豁免分支），手工验收清单见 §15.2。 |
