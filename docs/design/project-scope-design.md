# 项目作用域与授权（企业化 E2-P1/P2）

> 状态：**E2-P1 + E2-P2 + E3（审批职责分离 / 访问复核）已实现（工作树，待发版）**（2026-12-06）。前置：`identity-and-access-design.md`（E1 已发布 core v0.68.0 / 壳 v3.17.0）。
> 范围：项目边界 + 用户组/授权 + 任务/仓库/镜像/历史/Webhook 写操作以及 MCP/AI 工具的同源 `Decide`。资源搬迁、项目归档写冻结等在后续补。

## 1. 目标

1. 引入 `Project` 作为资源归属边界；存量数据全部归入 `default` 项目（ID=1）。
2. 引入 `Group`/`GroupMember`，授权可授予用户或用户组。
3. `role_bindings` 已有 `project_id`，E2 启用 `project_id>0` 与 `subject_type='group'`。
4. 单点决策 `authz.Decide(principal, action, projectID)`：HTTP 任务/仓库写操作先接；E2-P2 接 MCP/AI 与其余资源。
5. 前端项目切换器；任务/仓库列表按项目过滤；项目/授权管理页面。

## 2. 授权模型

- **全局绑定**（`project_id=0`）：admin / operator / readonly，语义与 E1 相同。
- **项目绑定**（`project_id>0`）：角色只在该项目内生效；用户可经多个用户组获得，取最高。
- 有效权限：
  - `read`：任意已认证用户（兼容 E1；项目过滤是视图能力，不是读隔离）。
  - `write`：全局 admin/operator，或项目 admin/operator。
  - `manage`：全局 admin，或项目 admin。
- 资源未归属（`project_id=0`）时只有全局绑定生效；迁移后不应再有此类业务资源。
- 全局 admin 不受项目限制；全局 operator 保留全局写权限（兼容存量部署，建议企业部署把 operator 改成「全局 readonly + 项目 operator」）。

## 3. 数据模型（core，migration v21）

- `projects(id, key unique, name, description, status, created_by, timestamps)`。
- `groups(id, key unique, name, description, created_by, timestamps)`。
- `group_members(id, group_id, user_id, created_at, unique(group_id,user_id))`。
- 资源加 `project_id`（not null default 0，索引）：
  `sync_tasks` / `repos` / `mirror_channels` / `history_channels` / `webhook_rules`。
- 迁移：
  1. 建三表；
  2. 确保 `projects(id=1,key=default,name=Default)`；
  3. 显式 `ALTER ADD project_id`；
  4. `UPDATE ... SET project_id=1 WHERE project_id=0`；
  5. 补 `project_id` 索引。
- `DefaultProjectID = 1` 为创建默认值；项目 key 不可改、默认项目不可删。

## 4. 决策入口

shell `internal/pkg/authz`：

```go
type Action string // read | write | manage

func Decide(global Role, projects map[uint]Role, action Action, projectID uint) bool
```

- `Principal` 增 `Projects map[uint]Role`；由 `AuthService.EffectiveAccess(ctx,userID)` 聚合：
  global + 用户直接绑定 + 用户所属组的绑定（按 project 取最高）。
- 会话/OIDC/API Key 认证时加载一次，放进 Principal / ctx；MCP/AI 工具层复用。
- 拒绝写操作写审计 `authz.deny`（资源/项目/所需能力）。

## 5. 执行边界（P1/P2）

- 强校验：任务创建/更新/删除/触发、仓库创建/更新/删除/批量删除。
- 跨项目引用：任务目标仓库、历史通道目标仓库、Webhook 规则关联任务属于其他项目时，
  调用方必须对该项目也有写权限；否则 A 的 operator 可以借任务/规则把内容推进 B。
- 列表：`GET /sync/tasks?project_id=`、`GET /repos?project_id=` 过滤。
- 创建默认：请求未带 `project_id` → `DefaultProjectID`。
- 资源项目通过 key 加载后判定；项目不可通过 update 搬迁（E2 不提供 move）。
- 镜像/历史通道/Webhook/MCP/AI：E2-P2 已接同一 `Decide`（见 §8）。

## 6. 验收

1. 用户仅持有项目 A operator：可改 A 的任务/仓库；改 B 的任务/仓库 403；审计有 deny。
2. 用户经组获得项目 B readonly：写 B 仍 403；读列表可过滤 B。
3. 全局 admin：A/B 均可写；可管理项目与授权。
4. 存量库升级：所有旧任务/仓库 project_id=1；旧 API Key/全局角色行为不变。
5. 创建不带 project_id 的任务/仓库 → default 项目。

## 7. 实现落点（E2-P1）

core：

- `model/project.go`（Project/Group/GroupMember）、migration v21；五类资源 `project_id`。
- `repository/{project,group}_repository.go`、`role_binding_repository.ListForUserAndGroups/ListByProject`。
- `service/project_service.go`（项目/组/授权 CRUD）、`AuthService.EffectiveAccess`。
- Task/Repo/Mirror/History/Webhook 创建默认 `DefaultProjectID`；任务/仓库列表支持 `project_id` 过滤。

shell：

- `internal/pkg/authz`：`Principal.Projects`、`Decide(global, projects, action, projectID)`。
- 会话/OIDC/DB API Key 认证时加载 `EffectiveAccess`；`/auth/me` 与登录响应下发 `projects`。
- 任务创建/更新/删除/触发、仓库创建/更新/删除/批量删除：handler 内按资源 `project_id` 调 `RequireProject`，拒绝写落 `authz.deny` 审计。
- 新端点：`/api/v1/projects`、`/api/v1/projects/{id}/grants`、`/api/v1/groups`、`/api/v1/directory/users`。
- 前端：顶栏项目切换器（localStorage 记忆）、任务/仓库列表项目过滤、创建表单 `project_id`、
  「项目与授权」页面（项目/用户组/授权管理）。

已验证：

- core `go test ./...`、壳 `go test ./...`、`golangci-lint run`、`npm run build:check` 全绿。
- 手工 smoke（临时 sqlite，migration v21）：admin 建项目 A/B 与两个 readonly 用户；
  A-operator 改 B 任务 403、B-operator 改 B 200、A-operator 建/改 A 200；
  列表 `project_id=2` 只返回 A；`authz.deny` 审计记录 actor/project/action。
- 浏览器 smoke：项目与授权页、顶栏切换项目后任务列表收窄到单项目。

## 8. E2-P2 实现（镜像/历史/Webhook/MCP/AI）

- 镜像中心：创建通道按请求 `project_id`；删除/执行/验证/目标改删测按通道（或目标所属通道）的
  `project_id` 调 `RequireProject(write)`。
- 历史同步：创建按请求 `project_id`；改删通道、目标、apply/push/sync、裁决写入/撤销、
  凭据轮换按通道项目判权；回滚按 `manage`（全局 admin 或项目 admin）。
- Webhook：规则跟随仓库项目（创建/更新/删除/事件重试都先解析仓库 `project_id`）。
- 路由层新增 `ProjectWriteGuard`：全局写角色或持有任意项目角色可进入 handler；
  精确项目判定仍在 handler（资源 project_id 只有加载后才知道）。回滚不再挂全局 `AdminGuard`。
- MCP/AI 工具：`dangerGuardProject` 在确认/预审批之前按资源 project_id 走同一 `Decide` ——
  `run_task` / `retry_sync_run` / `rebuild_task` / `sync_histsync_channel` /
  `set_histsync_override` / `rotate_history_target_credential` / `test_repo_connection`。
  全局 role 闸门保留给平台级危险工具（DR、记忆、权限模式、平台连通性）。
- `HistoryChannelDTO` 下发 `project_id`；镜像通道沿用 `projectId`；Webhook 规则 DTO 增加 `project_id`。

已验证（临时 sqlite + 真机 HTTP）：
- 历史通道：admin 在 B 建通道；A-operator 改 B `403`、B-operator 改 B `200`、A-operator 建 A `200`。
- Webhook 规则：B 项目仓库的规则，A-operator 改/删 `403`、B-operator 改 `200`，库内 `project_id=3`。
- 镜像通道：A-operator 删 B 通道 `403`、B-operator `200`。
- 工具层：项目 operator 只触发本项目任务/通道；其它项目与全局 readonly 无项目授权均 `forbidden`。
- `authz.deny` 审计包含 history-channel / task 等资源与 actor/project/action。

## 9. 后续

- 项目归档写冻结：已实现。`RequireProject` 在写/治理前检查项目状态，
  `archived` 一律 403（连全局 admin 也要先恢复项目）；MCP/AI 工具同步检查。
  创建资源时 `ensureProject` 同样拒绝归档项目。
- 资源搬迁：已实现 `POST /api/v1/projects/{id}/move`，源/目标都要 `manage`；
  core `MoveResource` 以 `project_id=source` 作为更新条件，防越权猜测 key。
  支持 task / repo / mirror_channel / history_channel / webhook_rule。

## 10. E3 实现（职责分离与访问复核）

### 10.1 强推审批：申请人 ≠ 批准人

- core `force_push_approvals` 新增 `requested_by`（migration v22）；审批请求写入
  审批人身份之前先落申请人，批准时校验二者不同。`Approve` 返回
  `ErrForcePushSelfApproval`，壳层映射为 `403`。
- 壳层 `RequestForcePushApproval` 传入 `Principal.Actor()`（会话/OIDC/API Key
  的真实身份）；执行器自动请求记为 `system:executor`，不会与人工批准冲突。
- 幂等语义保留：已批准的重复批准直接返回成功；自助批准在幂等短路之后判定，
  不会被重复调用绕过。
- 审批历史列表/详情下发 `requested_by`，便于审计回答「谁申请、谁批准」。
- 运维中心「强推审批」页签：待审/已放行/已用掉/已撤销过滤；全局写角色可
  手工申请（任务/分支/理由/目标 HEAD），全局 admin 可批准或撤销；申请人
  自身的「批准」按钮禁用并提示职责分离（后端 403 兜底）。

### 10.2 访问复核（access review）

- `GET /api/v1/ops/access-review`（全局 admin 只读）输出：
  - `generated_at` / `total_users` / `truncated`；
  - `summary`：用户数、活跃用户、全局管理员、项目数、项目授权数、活跃 API Key、
    无显式项目角色的 readonly 用户；
  - `users[]`：id/username/display_name/status/source/global_role/项目角色映射/
    活跃 Key 数/最后登录；
  - `projects[]` 与 `grants[]`：项目状态与授权主体（user/group）。
- `limit` 默认 500、最大 2000；真实总数仍返回，截断由 `truncated` 标记，
  避免超大目录下逐用户 `EffectiveAccess` 聚合拖垮请求。
- 权限：路由层 `AdminGuard` + handler 内 `RequireGlobalAdmin` 双保险；
  operator/readonly 均 `403`。

已验证：
- core `TestForcePushStore_SelfApprovalDenied`；审批 JSON 契约含 `requested_by`。
- 壳层 `TestAccessReview_AdminOnly`：operator `403`、admin `200`，
  报告含 default 项目与 seeded 用户。

### 10.3 审计统计（拒绝 / 失败 / 安全事件）

- `GET /api/v1/ops/audit-stats`（全局 admin 只读）：
  - 时间窗 `days`（默认 30，最大 365）与 `actor` 收窄；
  - `summary`：总数、`authz.deny`、失败、登录失败、CSRF 拒绝、安全事件、
    涉及 actor 数、拒绝主体数；
  - `by_action` / `by_resource` / `by_status` / `top_actors`；
  - `denied_by_actor`、`denied_by_project`（从拒绝详情解析 `project_id`）、
    `daily_denials`；
  - 分页扫描最多 `limit` 条（默认 5000，最大 10000），超出 `truncated=true`，
    统计只代表扫描窗口。
- 运维中心新增「安全审计」页签：时间窗/actor 过滤、汇总指标、下钻表，
  可导出 `authz.deny` CSV（走既有 `/ops/audit-report?format=csv`）。
- 已由 `TestAuditStats_AdminOnlyAndAggregation` 覆盖：operator `403`、
  admin 聚合计数（2 拒绝 / 3 失败 / 1 登录失败 / 项目 7 两次 / 当日两次）。
- 项目级审计报表待做；前端暂未提供搬迁入口（API/OpenAPI 已就绪）。