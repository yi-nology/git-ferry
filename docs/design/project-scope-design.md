# 项目作用域与授权（企业化 E2-P1）

> 状态：**E2-P1 已实现（工作树，待发版）**（2026-12-05）。前置：`identity-and-access-design.md`（E1 已发布 core v0.68.0 / 壳 v3.17.0）。
> 范围：E2-P1「项目边界 + 用户组/授权 + 任务/仓库写操作同源鉴权」。镜像/历史通道、Webhook、MCP/AI 的资源级鉴权在 E2-P2 接同一 `Decide`。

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

## 5. 执行边界（P1）

- 强校验：任务创建/更新/删除/触发、仓库创建/更新/删除/批量删除。
- 列表：`GET /sync/tasks?project_id=`、`GET /repos?project_id=` 过滤。
- 创建默认：请求未带 `project_id` → `DefaultProjectID`。
- 资源项目通过 key 加载后判定；项目不可通过 update 搬迁（E2-P1 不提供 move）。
- 镜像/历史通道/Webhook/MCP/AI：E2-P2 接 `Decide`（本阶段只落列与默认归属，不声称已隔离）。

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

## 8. E2-P2 待接

- Mirror/History/Webhook handler 与 MCP/AI 工具层改用同一个 `Decide`（当前仅落 `project_id`，默认归属，不声称已隔离）。
- 资源搬迁 API、项目归档后的写冻结、项目级审计报表。