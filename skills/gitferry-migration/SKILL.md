---
name: gitferry-migration
version: 1.0.0
description: "GitFerry 仓库搬迁双写（GitLab 跨实例迁移）：创建搬迁活动、添加仓库对、prepare 种子、观察双写/回扫、一致性校验与豁免、cutover 切换与 rollback。当用户要跨 GitLab 实例搬迁仓库、把旧实例仓库（含 Issue/MR/Wiki/Release/成员）迁到新实例、或问「搬迁活动/双写阶段/切换门禁」时触发。"
metadata:
  requires:
    bins: ["gitferry"]
  cliHelp: "gitferry migration --help"
---

# gitferry-migration（仓库搬迁双写）

**前置：** 先读 [`../gitferry-shared/SKILL.md`](../gitferry-shared/SKILL.md)。
**所有命令加 `--format json`。**

搬迁把**旧 GitLab 实例**的仓库（Git 引用 + 平台元数据）搬到**新 GitLab 实例**。
过渡期内**旧仓是唯一写入入口**，新仓在双写期**只读跟随**；切换前必须通过一致性门禁，
切换过程可回滚，全过程留审计。

## 0. 先分清三种「同步」（名字/场景容易撞车）

| | 身份镜像（mirror） | 历史同步（`histsync`） | **搬迁（本技能 `migration`）** |
|---|---|---|---|
| 场景 | 同仓换 module path 发快照 | 两个各自有完整历史的仓同步内容差异 | **跨 GitLab 实例整仓搬迁** |
| 产物 | 每 tag 孤儿快照 | 在目标树历史上叠加内容差异 | 目标仓 + 元数据（Issue/MR/Release/Wiki/成员…） |
| 阶段 | 无 | 通道/计划/裁决 | **prepare → dual_write → verifying → cutover** |
| 写入方向 | 单向快照 | 单向内容移植 | 单向（旧 → 新）；切换后目标可写、旧仓归档只读 |

> CLI 命令组是 **`gitferry migration`**，不要与 MySQL 数据导出类端点（`/api/v1/ops/migration`）混淆。

## 1. 核心概念

| 概念 | 含义 |
|---|---|
| **活动**（campaign） | 一次搬迁：源/目标平台 + `policy`（元数据类型、种子策略、回调地址等）+ 阶段 |
| **仓库对**（migration repo） | 活动内的一个 `源仓库 key → 目标 owner/name`；prepare 自动建目标仓并绑定托管同步任务 |
| **阶段**（phase） | `prepare` / `dual_write` / `verifying` / `cutover` / `completed` / `rolled_back` / `failed` |
| **Parity** | 一致性报告：Git refs（分支/tag/默认分支）+ 各元数据类型对齐 + 映射完整性 |
| **豁免**（waiver） | 对 Parity **阻塞项**（fail）中可豁免类别的显式人工豁免（fail→warn；必填原因；写审计）；`mapping`/`iid`/`refs` 不可豁免 |
| **运行记录**（run） | 每次 preflight/seed_git/seed_meta/sweep/verify/cutover/rollback 的摘要与错误 |

**元数据类型**（`--metadata-types` 逗号分隔；空 = 仅 Git 双写）：

```
label,milestone,issue,issue_comment,pull_request,cr_comment,release,wiki_page,protected_branch,member,setting
```

依赖约束：`issue_comment` 需要 `issue`；`cr_comment` 需要 `pull_request`。
`seed_strategy` 当前只支持 `api_replay`（其他值会被拒绝；`gitlab_native_import` 尚未实现）。

## 2. 阶段语义与允许动作

```
prepare ──(全部仓库对预检+种子成功)──▶ dual_write ──(verify 通过)──▶ verifying
                                            ▲                          │
                                            │                          ├─(verify 失败)──▶ dual_write
                                            └────(自动/人工回滚)──── cutover ◀─(用户确认 cutover)
                                                                       │
                                                                       ├─(全部成功)──▶ completed
                                                                       └─(失败/中止)──▶ dual_write / failed / rolled_back
```

| 阶段 | 含义 | 允许动作 |
|---|---|---|
| `prepare` | 活动初始态；可添加仓库对 | `add-repo`、`prepare`（可重入）、`rollback` |
| `dual_write` | Git/元数据持续从源收敛到目标；已映射的源仓成员在目标侧只读 | `verify`（写，需 `--yes`）、`rollback`（`prepare` 不再可用） |
| `verifying` | Parity 已通过，等待切换；源仍可写，新事件继续应用 | `verify`（复跑）、`cutover`、`rollback` |
| `cutover` | 冻结源仓、最终追平、最终门禁、启用目标；失败自动回滚 | `rollback` / 自动恢复 |
| `completed` | 终态只读：目标已可写，源仓保持 archived，托管任务已禁用、webhook/规则已清理 | 只读 |
| `rolled_back` | 终态：人工中止，源仓恢复可写，目标保持只读快照 | 只读 |
| `failed` | 自动回滚失败 / 半切换，需人工介入 | 可 `rollback` 尝试收尾 |

> 活动阶段是各仓库对状态的聚合；单仓失败不阻塞其他仓双写，但阻塞活动进入 `verifying/cutover`。
> 每次阶段转换写 `MigrationRun` 与操作审计；条件不满足返回明确错误，不会隐式跳转。

## 3. 标准流程

```bash
# ① 查平台 ID 与源仓库 key
gitferry platform +list --format json                 # 取源/目标 GitLab 的 platform id
gitferry repo +list --format json                     # 取源仓库 key

# ② 建活动（写，需 --yes）
gitferry migration +create \
  --name "prod-gitlab-2026q4" \
  --description "旧 GitLab → 新 GitLab" \
  --source-platform-id 1 --target-platform-id 2 \
  --callback-url "https://ferry.example/api/webhook/receive/{repo_key}" \
  --metadata-types label,milestone,issue,issue_comment,pull_request,cr_comment,release,wiki_page,protected_branch,member,setting \
  --seed-strategy api_replay \
  --project-id 1 --yes --format json

# ③ 加仓库对（写，需 --yes）；可加多个（多仓库活动 callback_url 必须含 {repo_key} 占位符）
gitferry migration +add-repo --campaign-id 4 \
  --source-repo-key gitlab/src/app --target-owner dst-group --target-name app \
  --yes --format json
gitferry migration +repos --campaign-id 4 --format json

# ④ prepare：预检 + 建目标仓 + 接线 + Git 种子 + 元数据种子（写，长操作，可重入）
gitferry migration +prepare --campaign-id 4 --yes --format json

# ⑤ 观察双写/回扫（只看）
gitferry migration +runs --campaign-id 4 --repo-id 8 --format json

# ⑥ 一致性校验（写，需 --yes；通过进入 verifying，失败留在/回到 dual_write）
gitferry migration +verify --campaign-id 4 --yes --format json
gitferry migration +parity --repo-id 8 --format json

# ⑦ 阻塞项豁免（可选，写；只对 blocking 的 fail 项，unsupported 警告不能/无需豁免）
# 从 +parity JSON 的 checks[] 里取 status=fail 的 category/key（blocking 行由它们格式化而来）
gitferry migration +waiver-add --repo-id 8 \
  --category release --key "gitlab/src/app:v2.0.0" \
  --reason "v2.0.0 标题差异已与发布负责人确认可接受" --yes --format json
gitferry migration +waivers --repo-id 8 --format json

# ⑧ 切换（危险：归档源仓并启用目标仓，必须用户确认后加 --yes）
gitferry migration +cutover --campaign-id 4 --yes --format json

# ⑨ 中止/回滚（危险）
gitferry migration +rollback --campaign-id 4 --reason "窗口取消，回退双写" --yes --format json
```

### `+create` 参数要点

- 必填：`--name`、`--source-platform-id`、`--target-platform-id`、`--callback-url`（prepare 会把它注册为源仓 webhook 回调，**源 GitLab 必须能回调 git-ferry**，接收路由形如 `https://<git-ferry>/api/webhook/receive/{repo_key}`）。
  - 单仓库活动可直接写完整回调 URL；**多仓库活动必须保留 `{repo_key}` 占位符**，prepare 会为每个源仓替换为实际的 `source_repo_key`（否则 prepare 拒绝，避免所有仓库的 webhook 都打到同一个仓库 key）。
- 可选：`--description`、`--metadata-types`（逗号分隔，留空=只做 Git 双写）、`--seed-strategy`（默认 `api_replay`）、`--project-id`。
- 源/目标必须是**不同实例**的 GitLab；同实例或同 platform id 会被拒绝（首期只支持跨实例 GitLab → GitLab）。
- 策略在进入 `dual_write` 后不可修改（仅展示字段可改；CLI 未暴露 update，可用 raw API `POST /api/v1/migration/update`）。

### `+prepare` 做了什么

1. **预检**（fail-closed）：平台/仓库/目标仓为空、源仓未归档、回调地址等；目标路径已有非空仓直接拒绝。
2. **建目标仓**（或绑定已存在的空仓）与本地 `Repo` 记录。
3. **托管同步任务** `mig-<campaignID>-<repoID>`：`SyncMode=all`、`* → *`、定时兜底 `*/10 * * * *`、tags/submodules/prune/force；请求 `wiki_page` 时启用 `SyncWiki`。
4. **接线**：源仓注册迁移 webhook（push/tag_push/issues/merge_requests/note）+ 触发规则 `migration:<campaignKey>`。
5. **Git 种子**：立即全量同步；对齐目标默认分支。
6. **元数据种子**（仅当请求了 `metadata_types`）：按依赖顺序 `labels → milestones → issues 与 MRs 按源 IID 升序交错创建（含各自评论/备注） → releases → settings → protected_branch → members`；`pending` 映射先写后建，支持崩溃续跑、重试幂等。
7. 成功后仓库对/活动进入 `dual_write`；失败项写入报告，活动保持 `prepare` 可重试。

### 双写期（`dual_write`）观察面

- **Git**：源仓 push/branch/tag webhook 触发托管任务；10 分钟 cron 兜底 + 日常对账。
- **元数据**：`issue.*` / `cr.*` / `comment.*` 事件入 `migration_event_jobs` 队列，后台 worker 按源快照权威回查收敛（重复/乱序安全）；非系统备注才入队。
- **周期回扫**：默认每 300 秒按仓库对全量对比收敛，补齐丢失事件、删除传播与设置/成员变化；目标侧人工旁路改动会被源覆盖并记 `target_drift` 告警。
- **删除传播**：默认跟源（issue/MR 关闭，评论/备注与 release 删除，Git 分支/tag 由任务 prune/tag 同步跟随）；label/milestone/protection/member 源缺失仅告警、不自动删除。
- **目标只读**：双写期已映射的源仓成员在目标侧被统一降为只读（`read`/Reporter）；目标仓不接受人工写入（即使有管理员旁路也会被 Parity 发现并覆盖/告警）。
- 查询记录：`+runs` 看历史（`preflight/seed_git/seed_meta/sweep/verify/cutover/rollback` 及错误），`+repos` 看逐仓 `state`、`sync_task_key`、`target_writable`、`last_error`、`parity_checked_at`。

### `+verify` 与 Parity

`+verify` 执行完整 Parity（Git refs + 按 policy 请求的元数据 + 映射完整性），把逐仓报告落库并合并；
它是写操作（会更新阶段与报告），默认需确认（脚本加 `--yes`）。
全部通过 → 活动进入 `verifying`；失败 → 留在/退回 `dual_write`，报告列出 `blocking` / `warnings` / `unsupported`。
`+parity --repo-id` 读取**最近一次**落库报告（没跑过 verify 会报 `no parity report recorded yet`）。

常见检查类别（`category`）与 key 形态（报告 key 统一带 `<source_repo_key>:` 前缀）：

| category | 检查内容 |
|---|---|
| `refs` | 分支名/SHA、tag 名/指向 SHA、默认分支；目标多出的分支/tag 也算 fail（**不可豁免**） |
| `mapping` / `iid` | 映射状态与目标编号、IID 对齐（**不可豁免**） |
| `label` / `milestone` / `issue` / `issue_comment` / `pull_request` / `cr_comment` / `release` | 逐对象对齐与内容指纹；`unsupported` 类别承载降级告警 |
| `setting` / `protected_branch` | 可表达字段一致性 |
| `member` | 已映射目标成员权限应为双写期只读 `read`；未映射成员 `warn` 不阻塞 |
| `wiki` | 托管任务已绑定且启用 `sync_wiki`；`unsupported` `wiki/refs` 警告见下 |

### 豁免（waivers）

豁免只作用于报告里的**阻塞项（`CheckFail`，出现在 `blocking` 列表）**：把 `fail` 转为 `warn` 并重算 `passed`。
`mapping`、`iid`、`refs` 三类**禁止豁免**（服务端直接拒绝）。
**`unsupported` 类别下的检查是 `warn`/`skip`，只会进 `warnings`/`unsupported`，从不进入 `blocking`；对它登记豁免是 no-op（不会生效），不需要也不应该这样做。**

`category` 与 `key` 必须取自 `+parity` 返回 JSON 的结构化 `checks[]` 条目中 `status=="fail"` 的那一项
（`blocking` 列表只是由 `checks` 格式化出的展示行；不要从展示字符串猜解析，key 本身可能含冒号）。
例如 checks 条目 `{"category":"release","key":"gitlab/src/app:v2.0.0","status":"fail",...}`
→ `--category release --key "gitlab/src/app:v2.0.0"`：

```bash
# 查看报告：checks[] 每项含 category/key/status/detail；status=fail 的项即阻塞项
gitferry migration +parity --repo-id 8 --format json

# 用 checks[] 里的 category 与完整 key（key 已含 <source_repo_key>: 前缀）登记豁免
gitferry migration +waiver-add --repo-id 8 \
  --category release \
  --key "gitlab/src/app:v2.0.0" \
  --reason "v2.0.0 标题差异已与发布负责人确认可接受" --yes --format json

gitferry migration +waiver-delete --repo-id 8 \
  --category release --key "gitlab/src/app:v2.0.0" --yes --format json
```

同一 `(repo_id, category, key)` 重复登记为 upsert（更新原因/操作人）。豁免在后续 Verify 与 cutover 最终门禁中同样生效。

### `+cutover` 做了什么（危险）

前置：活动处于 `verifying`，且每个仓库对状态为 `verifying`。步骤：

1. **冻结源仓**：调用 GitLab archive 归档源项目（阻断写入）；失败 fail-closed，不改目标。
2. **排空 + 最终追平**：等任务/作业完成，触发托管 Git 同步收敛。
3. **最终门禁**：冻结后**重新执行**完整 Parity（不复用 verifying 旧报告）；未豁免失败项 → 自动回滚。
4. **启用目标**：请求了 `member` 时按源仓**实时权限**恢复已映射目标成员角色（任一失败会补偿回只读并回滚）；随后置 `TargetWritable=true`。
5. **收尾**：删源仓迁移 webhook/规则、禁用托管任务（保留历史）、标记 `completed`；收尾失败记 warning 不撤销切换。

切换自动化步骤 1–3 失败会**自动回滚**（解冻源仓、目标保持只读、活动回 `dual_write` 或 `verifying`）；
回滚本身失败则标 `failed` 并告警，必须人工介入。**cutover 前必须向用户确认并展示影响面**（源仓将被归档只读）。

### `+rollback` 做了什么（危险）

人工中止：解冻已被冻结的源仓（失败即 `failed`，绝不静默停在不一致状态）→ 删除迁移 webhook/规则 →
禁用托管任务 → 仓库对/活动标 `rolled_back`。目标仓保留为**只读快照**，不会删除。
`rolled_back` 是终态；再次搬迁需新建活动。

## 4. 实现边界与保真声明（必须如实告知用户）

**当前实现阶段**：M1（基座 + Git 双写 + 状态机 + cutover/rollback 骨架）与
M2（元数据种子/事件/回扫/删除传播/Parity/豁免/成员角色恢复/outbox/worker）均已实现。

**明确不迁移 / 不支持（首期边界）**：

- 仅支持 **GitLab → GitLab 跨实例**；不支持双向双写、同实例换 group、其他平台组合。
- 不迁移 CI/CD 变量、Runner、Pipeline 历史、Container/Package Registry、Snippet、Epic。
- 不做用户/权限的逐人实时等价；`member_map` 未暴露在 `+create` 接口，未映射/目标不存在的成员会被跳过并在报告列出。
- `seed_strategy` 只有 `api_replay`；`gitlab_native_import` 不可用。

**保真边界（如实告知、不静默；具体见 Parity 报告与运行摘要的 `warnings`/`unsupported`/降级记录）**：

| 对象 | 保真说明 |
|---|---|
| 通用 | 作者/时间由目标平台按调用身份重置（不保留源作者与原始时间）；目标侧人工旁路改动以源为准覆盖并告警 |
| Issue/MR 评论 | **系统备注（`system=true`）不复制**（事件直接跳过；Parity 报 `unsupported/system_notes`） |
| MR | **draft 状态不镜像**：降级为普通非草稿 MR，并报 `draft/<iid>`；approvals/reviewers/resolved 状态不复制；merged 源 MR 在目标映射为 closed + 镜像说明备注（不重放合并提交，分支内容由 Git 同步保证） |
| Release | tag/title/body 对齐；**Release 附件（assets）不复制**，报告列出缺失清单（`release_assets/<tag>`） |
| Wiki | 不走 Wiki API，而是托管同步任务开启 `SyncWiki` 做 **Git wiki 仓同步**；Parity 只校验 `sync_wiki` 已启用，**不逐页比对 refs**（`unsupported/wiki/refs`），页面附件随 git 复制 |
| 成员 | 双写期已映射的源仓成员在目标侧统一**只读（read/Reporter）**；cutover 时按成员映射恢复为源仓实时权限（write/admin/read）；未映射或目标不存在的成员跳过并报告 |
| IID | Issue/MR 按源 IID 升序交错创建以尽量保持 `#123`/`!123` 引用有效；无法对齐时 Parity 报 `iid` 类别 fail（`detail` 为 `source iid=… target iid=…`）并**阻塞 cutover**（不可豁免） |
| 项目设置/保护分支 | 仅 SDK 可表达字段；无法表达的高级规则报告 |
| 目标只读 | 依赖 GitLab 权限模型；管理员旁路修改可被 Parity 检测/覆盖，但不承诺防恶意管理员 |

## 5. 安全规则

1. **`+cutover` 会归档源仓并启用目标仓**——破坏性 + 对外可见；必须用户明确确认后才执行（脚本加 `--yes`）。
2. **`+rollback` 会解冻源仓、删 webhook/禁用托管任务、终止活动**——需用户确认。
3. **`+prepare` 会在目标建仓、注册源仓 webhook、全量种子并写目标元数据**——需用户确认；且要求源 GitLab 能回调 `callback_url`。
4. `+create` / `+add-repo` / `+prepare` / `+verify` / `+waiver-add` / `+waiver-delete` 为写操作，默认需确认，脚本场景统一 `--yes`；只读命令（`+list` / `+get` / `+repos` / `+runs` / `+parity` / `+waivers`）无需确认。
5. 不猜测 `campaign_id` / `repo_id`：先 `+list` / `+repos` 取真实 ID。
6. 报告里的 `blocking` 项不要用豁免绕过：`mapping`/`iid`/`refs` 不允许豁免，必须修复源头（补扫/重试/修映射或重新种子）。
7. 凭据：API Key 用 `GITFERRY_TOKEN` 环境变量或配置，不写进命令行/日志。

## 6. 常见陷阱

| 现象 | 原因 | 处理 |
|---|---|---|
| `create` 报 platform 必须是 GitLab / 不同实例 | 首期只支持跨实例 GitLab → GitLab | 检查 `platform +list` 的 type 与实例 URL |
| `create` 报 `callback_url` 必填 | 建活动未填源仓 webhook 回调地址（CLI / HTTP / MCP / UI 创建入口均校验） | 填源 GitLab 可达的接收地址；多仓库活动用 `https://<git-ferry>/api/webhook/receive/{repo_key}` 模板 |
| `prepare` 报 `callback_url must contain {repo_key} placeholder for multi-repo campaigns` | 多仓库活动用了固定回调 URL，只能路由到单个仓库 key | 重建活动并使用含 `{repo_key}` 占位符的回调地址（策略不可改） |
| `prepare` 报 `policy.callback_url is required` | 仅可能来自旧版本遗留的空回调活动 | 回滚/重建活动（策略进入双写后不可改） |
| `prepare` 报目标仓非空 | 目标 owner/name 已存在且有分支 | 换目标路径，或确认空仓后重试 |
| `prepare` 报 `target repo is not empty` 重试仍失败 | 首次部分失败后目标已有分支 | 确认目标空仓/清空后重试；已部分种子时按映射续跑 |
| `add-repo` 报 `repos can only be added while campaign phase=prepare` | 已进入 `dual_write` | 无法再加仓；需新活动 |
| `add-repo` 报源仓已绑定其他非终态活动 | 映射身份键全局唯一，同一源仓不能同时属于两个活动 | 结束/回滚旧活动或换源仓 |
| `+parity` 报 `no parity report recorded yet` | 还没跑过 `+verify`（该命令只读最近一次落库报告） | 先 `gitferry migration +verify --campaign-id <ID> --yes` |
| `verify` 失败且 `blocking` 仅含可豁免类别（非 `mapping`/`iid`/`refs`） | 保真/语义差异（如 `release`、`member`、`issue`、`label`） | 从 `+parity` JSON 的 `checks[]` 取 `status=fail` 项的 `category`/`key` 登记豁免（`+waiver-add`），再 `+verify --yes` 复跑 |
| `verify` 失败含 `mapping`/`iid`/`refs` | 数据未收敛或目标有旁路写入 | **不能豁免**；等 sweep/重试收敛、检查目标是否被人工改动，再复跑 |
| 豁免登记后仍阻塞 | `category`/`key` 未按 checks 原值填写（少了 `<source_repo_key>:` 前缀、拼写不一致，或对 `unsupported` 警告登记） | 用 `+parity` JSON 的 `checks[]` 取 `category` 与完整 `key`（如 `release` + `gitlab/src/app:v2.0.0`） |
| `cutover` 报 `requires phase=verifying` | 没通过 verify 或活动在其他阶段 | 先 `+verify --yes` 到 `verifying` |
| `cutover` 失败且活动回 `dual_write` | 冻结后最终门禁/追平/成员恢复失败，已自动回滚 | 看 `+runs` 的 `cutover` 错误与最新 `+parity`，修复后重新 verify → cutover |
| 活动 `failed` | 自动回滚（解冻/补偿）也失败 | 立即人工检查源/目标两侧状态（源是否仍归档、目标是否只读），再决定 `+rollback` 或手工恢复 |
| 目标成员看不到写权限 | 双写期正常：已映射的源仓成员在目标侧被强制只读 | 等 cutover 恢复角色；未映射成员需服务端预配置 `member_map`（当前暴露接口不可配置）或目标同名用户 |
| 目标侧 Release 少附件 / 缺系统备注 / MR 非 draft | 已知保真边界 | 如实告知用户并按报告豁免或手工补 |

## 7. REST API 对照（raw API / curl）

所有写操作同样需要项目写权限与审计；请求/响应统一 Envelope（`{ok,data,error,meta}`）。

| 动作 | 方法与路径 | 参数 |
|---|---|---|
| 列表 | `GET /api/v1/migrations` | query: `project_id`（可选）、`offset`、`limit` |
| 详情 | `GET /api/v1/migration` | query: `id` |
| 建活动 | `POST /api/v1/migration/create` | body: `name`、`description`、`source_platform_id`、`target_platform_id`、`callback_url`、`metadata_types[]`、`seed_strategy`、`project_id` |
| 改展示字段 | `POST /api/v1/migration/update` | body: `id`、`name`、`description` |
| 加仓库对 | `POST /api/v1/migration/repo/add` | body: `campaign_id`、`source_repo_key`、`target_owner`、`target_name` |
| 仓库对列表 | `GET /api/v1/migration/repos` | query: `campaign_id` |
| prepare | `POST /api/v1/migration/prepare` | body: `campaign_id` |
| verify | `POST /api/v1/migration/verify` | body: `campaign_id` |
| cutover | `POST /api/v1/migration/cutover` | body: `campaign_id` |
| rollback | `POST /api/v1/migration/rollback` | body: `campaign_id`、`reason` |
| 运行记录 | `GET /api/v1/migration/runs` | query: `campaign_id`、`repo_id`（可选）、`offset`、`limit` |
| 最近 Parity | `GET /api/v1/migration/parity` | query: `repo_id` |
| 豁免列表 | `GET /api/v1/migration/waivers` | query: `repo_id` |
| 登记豁免 | `POST /api/v1/migration/waiver` | body: `repo_id`、`category`、`key`、`reason` |
| 撤销豁免 | `POST /api/v1/migration/waiver/delete` | body: `repo_id`、`category`、`key` |

```bash
# 示例：用 CLI 的 raw api 调用（或直接 curl 带 X-API-Key）
gitferry api GET /api/v1/migrations --format json
gitferry api POST /api/v1/migration/verify --body '{"campaign_id":4}' --format json

curl -sS -H "X-API-Key: $GITFERRY_TOKEN" \
  "$GITFERRY_BASE_URL/api/v1/migration/parity?repo_id=8"
```

便捷命令覆盖全部常用动作（见 `gitferry migration --help`），列表分页可用 raw API 的 `offset/limit`。

## References

- [gitferry-shared](../gitferry-shared/SKILL.md) —— 认证、Envelope、安全规则
- [gitferry-repo](../gitferry-repo/SKILL.md) / [gitferry-task](../gitferry-task/SKILL.md) —— 源仓库 key、托管同步任务
- [gitferry-ops](../gitferry-ops/SKILL.md) —— 全局审计链与运维面
- [gitferry-histsync](../gitferry-histsync/SKILL.md) —— 双仓内容差异发布（与整仓搬迁不同）
