# 身份与访问控制设计（企业化 E1：身份与会话）

> 状态：E1 已发布（core v0.68.0 / 壳 v3.17.0，2026-12-05）；
> E2 已实现（`project-scope-design.md`，工作树待发版）；E3 审批职责分离 + 访问复核已实现（见 `project-scope-design.md` §10）。
> 范围：E1「身份与会话」。E2「项目边界与作用域授权」、E3「审批与合规闭环」只给边界，不在本文件实施。
> 关联：`ROADMAP.md`（可靠性 R1–R4 不冲突，本线在其后并行）。

## 1. 为什么现在做

可靠性路线解决的是「任务不丢、不重复、可接管」。企业采购问的是另一组问题：

| 企业必问 | 当前答案 | 证据 |
|---|---|---|
| 多人怎么隔离权限？ | 登录页粘贴 API Key；只有 1 个共享 key + 3 个全局角色，没有用户库、用户组、资源范围 | `frontend/src/views/login/Login.vue`、`internal/pkg/authz/authz.go`、`conf/config.example.yaml` |
| 谁批准的危险操作？ | 强推审批已有 DB 持久化与一次性消费，但**没有申请人字段**，也就无法强制「申请人 ≠ 批准人」 | `git-ferry-core/model/force_push_approval.go`、`service/forcepush_store.go` |
| 离职/换岗怎么回收？ | API Key 静态注册在环境变量/进程内（`SetScopedAPIKey`），无归属、无过期、无吊销、无 last-used | `biz/handler/git_sync/apikey.go` |
| 审计里是谁？ | `api-key:<8 位指纹>` 或 `oidc:<sub>`，没有稳定人员身份；同一人换 key 即断链 | `biz/router/git_sync/auth_hook.go`、`biz/handler/git_sync/audit.go` |

这四条不补，审批、配额、合规报表、多租户都只能长在沙子上。因此先做**身份底座**，而不是先加页面或加审批表单。

## 2. 程序分解

| 阶段 | 内容 | 交付判据 | 预估 |
|---|---|---|---|
| **E1（本文）** | 用户目录、本地登录、会话、API Key 生命周期、OIDC JIT、审计真实身份、全局角色绑定 | 多用户可登录/吊销；离职停用即时生效；审计能回答「是谁」 | 2–3 周 |
| **E2** | `Project` 边界、资源 `project_id`、用户组、作用域授权、`Decide` 单点、MCP/AI 工具同源鉴权 | 项目 A 的 operator 改不到项目 B；跨项目越权被审计拒绝 | 2–3 周 |
| **E3** | 审批职责分离、权限变更审计、访问复核（access review）、合规导出、保留策略 | 申请人≠批准人；季度复核可出报告 | 1–2 周 |

E2 的 `role_bindings.project_id` 在 E1 就建好（E1 只允许 0=全局），避免二次改唯一索引。
E1 不做多租户、不做 SAML、不做 SCIM/LDAP、不做 MFA、不做完整 OIDC Code Flow（RS256/JWKS）。

## 3. E1 目标与非目标

### 目标

1. 引入稳定人员身份：`users` 表，支持本地密码账号与 OIDC JIT 账号。
2. 引入服务端会话：HttpOnly Cookie + CSRF，可列出、可单条吊销、可全量吊销。
3. API Key 生命周期：归属用户、可命名、可过期、可吊销、记录 last-used；明文只展示一次。
4. 角色从「JWT/Key 声明」升级为「用户绑定」，但**语义仍是全局三角色**（admin/operator/readonly），不改变现有路由守卫的放行规则。
5. 审计记录真实身份：`actor_user_id` + `actor_source`，并保持旧哈希链可验证。
6. 完全兼容存量部署：环境变量 API Key、`SetScopedAPIKey`、内网自定义 `AuthMiddlewareProvider` 继续工作。

### 非目标（E1 明确不做）

- 资源级/项目级授权（E2）。
- 用户组（E2，与项目授权一起做才有意义）。
- MFA/TOTP、SCIM/LDAP、SAML、OIDC Authorization Code + PKCE + JWKS（E1 保留现有 HS256 Bearer 与反代注入）。
- 审批流改造（E3）。
- 审计日志保留策略/合规导出范围扩展（E3）。

## 4. 架构决策

### 4.1 身份数据放 core，认证传输放壳

`git-ferry-core/model/config.go` 现有注释写着「用户登录 / API Key / SSO 不属于本库」。E1 调整这条边界：

- **core 负责身份数据与领域操作**：`users / role_bindings / auth_sessions / api_keys` 的模型、仓储、服务、迁移。理由：core 持有唯一数据库与版本化迁移机制；用户停用要同时吊销会话与 Key，放在同一个服务调用里完成，避免壳层分两步漏掉。
- **壳层负责认证传输**：Cookie 解析/签发、CSRF、OIDC Bearer 校验、登录限流、路由守卫。core 不解析 HTTP、不设置 Cookie。
- **内网壳**继续可以只用自定义 `AuthMiddlewareProvider`；它写入的用户名按外部身份处理（`actor_source=external`，`actor_user_id=0`），不强制建用户行。

这条边界变更需要同步修改 `model/config.go` 的注释，避免下一位维护者按旧原则把身份表拆出去。

### 4.2 兼容矩阵

| 入口 | E1 行为 |
|---|---|
| 环境变量主 API Key | 继续可用；映射到 bootstrap admin 用户身份（`actor_source=env_key`），角色仍由 `server.api_key_role` 决定 |
| `SetScopedAPIKey` 注册的进程内 Key | 继续可用；按 `api-key:<指纹>` 审计，无用户行 |
| OIDC HS256 Bearer | 校验通过后 JIT 建/查用户；首次绑定的角色取 `role_claim`（缺失用 `default_role`），之后以本地绑定为准 |
| 内网自定义 Provider | 原样优先；不进入会话/CSRF 链路 |
| 浏览器旧前端（localStorage Key） | 继续支持「API Key 登录」页签；不强制迁移 |
| CLI / MCP / AI | 继续用 API Key；MCP 工具的角色判断不变（E2 再接资源范围） |

### 4.3 角色绑定模型（为 E2 预留）

不把 `role` 放在 `users` 表上，而是 `role_bindings(subject_type, subject_id, role, project_id)`：

- E1 只有 `subject_type='user'`、`project_id=0`（全局），唯一索引 `(subject_type, subject_id, project_id)`。
- E2 增加 `subject_type='group'` 与 `project_id>0`，无需改表结构，只需放开 API 校验与补 `projects` 表。
- 有效角色取最高：admin > operator > readonly。

## 5. 数据模型（core）

### 5.1 `users`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uint PK | |
| `username` | varchar(64) unique not null | 小写规范化；`[a-z0-9._-]{3,64}` |
| `display_name` | varchar(128) not null default '' | 展示名 |
| `email` | varchar(255) not null default '' | 可空语义用空串；索引 |
| `source` | varchar(16) not null default 'local' | `local` / `oidc` / `bootstrap` / `external` |
| `external_id` | varchar(255) NULL unique | OIDC 用 `issuer + "\|" + sub`；`issuer` 可空（单 IdP 时退化为 `"\|sub"`）；本地用户为 NULL |
| `password_hash` | varchar(255) not null default '' | Argon2id PHC；OIDC 用户为空 |
| `must_change_password` | bool not null default false | 首次登录/管理员重置后为 true |
| `status` | varchar(16) not null default 'active' | `active` / `disabled` |
| `last_login_at` | datetime NULL | |
| `created_at` / `updated_at` | datetime | |

约束与索引：`username` 唯一；`external_id` 唯一（NULL 不冲突）；`status` 索引。

`username` 冲突处理：OIDC JIT 的候选名（`preferred_username` 或 `sub`）若已被其他 source 占用，按 `<base>-<external_id 前 8 位>` 生成，仍冲突则追加序号；身份键始终是 `external_id`，用户名只用于展示与本地登录。

> MySQL 与 SQLite 对「多个 NULL 的唯一索引」行为一致，因此 `external_id` 用可空指针而不是空串。
> `email` 不做唯一：企业里同一邮箱可能对应服务账号，唯一性由管理员约束。

### 5.2 `role_bindings`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uint PK | |
| `subject_type` | varchar(16) not null | E1 仅 `user` |
| `subject_id` | uint not null | user id |
| `role` | varchar(16) not null | `admin` / `operator` / `readonly` |
| `project_id` | uint not null default 0 | 0=全局；E2 才允许 >0 |
| `created_by` | uint not null default 0 | 操作者 user id |
| `created_at` | datetime | |

唯一索引 `(subject_type, subject_id, project_id)`；`project_id` 索引。

### 5.3 `auth_sessions`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uint PK | 会话展示/吊销用 |
| `token_hash` | char(64) unique not null | 仅存 SHA-256(token) |
| `user_id` | uint not null index | |
| `created_at` | datetime | 绝对过期起点 |
| `last_seen_at` | datetime | 滑动过期起点 |
| `expires_at` | datetime index | 取 idle 与 absolute 的较早者 |
| `revoked_at` | datetime NULL | |
| `ip` | varchar(64) | 登录时记录，不随请求更新 |
| `user_agent` | varchar(512) | 截断 |

清理：core 启动后起每日 janitor（`service/auth_janitor.go`），删除 `expires_at` 或 `revoked_at` 超过 7 天的会话；`api_keys` 不物理删除（保留审计线索）。

### 5.4 `api_keys`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uint PK | |
| `name` | varchar(100) not null | 用途 |
| `key_hash` | char(64) unique not null | SHA-256(明文) |
| `prefix` | varchar(16) not null | 展示用，如 `gf_AbCdEf…` |
| `user_id` | uint not null index | 归属 |
| `role` | varchar(16) not null default '' | 空=继承归属用户角色；非空不得高于归属用户角色 |
| `expires_at` | datetime NULL | 空=不过期 |
| `last_used_at` | datetime NULL | 最多每分钟更新一次 |
| `revoked_at` | datetime NULL | |
| `created_by` | uint not null default 0 | |
| `created_at` | datetime | |

### 5.5 `operation_logs` 扩展

新增列（全部有默认值，旧行不受影响）：

- `actor_user_id` uint not null default 0
- `actor_source` varchar(16) not null default ''
- `request_id` varchar(64) not null default ''

**哈希链兼容**：`ComputeEntryHash` 的 payload 采用条件扩展——仅当 `actor_user_id != 0 || actor_source != "" || request_id != ""` 时加入这三个键。旧行三列为零值，重算 payload 与旧算法逐字节一致，`VerifyAuditChain` 可跨新旧条目验证。新增字段本身也被哈希覆盖。

### 5.6 迁移 v16

新增一条只追加迁移（`Version: 16`，`Name: "identity and sessions (users, roles, sessions, api keys)"`）：

1. `AutoMigrate(&User{}, &RoleBinding{}, &AuthSession{}, &APIKey{})` 建表。
2. `addTableColumnsIfMissing(tx, TableOperationLogs, &OperationLog{}, {...})` 补三列。
3. 显式补 `operation_logs.actor_user_id` 索引（`HasIndex` 幂等）。

同时把四个模型登记进 `model/init.go` 的 `allModels`（新装/基线路径）。不修改任何已发布迁移。

## 6. core 服务 API

新增 `service/identity_service.go`，由 `Service.Auth()` 暴露；壳层不直接碰仓储。

```go
type AuthService struct { /* users, bindings, sessions, keys, oplogs, now */ }

// 认证与会话
Authenticate(ctx, username, password string) (*model.User, error)
CreateSession(ctx, userID uint, ip, ua string, idleTTL, absTTL time.Duration) (token string, sess *model.AuthSession, err error)
ValidateSession(ctx, token string, idleTTL, absTTL time.Duration) (*model.User, string, *model.AuthSession, error) // role 字符串，壳层映射为 authz.Role
RevokeSession(ctx, sessionID, actorUserID uint) error
RevokeUserSessions(ctx, userID, exceptSessionID uint) (int64, error)
ListSessions(ctx, userID uint) ([]model.AuthSession, error)
ChangePassword(ctx, userID uint, current, next string) error
ResetPassword(ctx, userID uint, next string, mustChange bool) (string, error) // 空 next = 生成并返回明文一次；非空返回空串

// 用户目录
CreateUser(ctx, req CreateUserInput) (*model.User, error)
UpdateUser(ctx, userID uint, req UpdateUserInput) (*model.User, error)
SetUserStatus(ctx, userID uint, status string, actor uint) error
ListUsers(ctx, filter UserFilter) ([]model.User, int64, error)
GetUser(ctx, userID uint) (*model.User, error)

// 角色绑定
SetUserRole(ctx, userID uint, role string, actor uint) error
EffectiveRole(ctx, userID uint) (string, error)

// OIDC JIT
EnsureExternalUser(ctx, source, issuer, subject, username, email, initialRole string) (*model.User, error)

// API Key
CreateAPIKey(ctx, ownerID uint, name, role string, expiresAt *time.Time, actor uint) (plain string, key *model.APIKey, err error)
VerifyAPIKey(ctx, plain string) (*model.User, string, *model.APIKey, error)
ListAPIKeys(ctx, ownerID uint, all bool) ([]model.APIKey, error)
RevokeAPIKey(ctx, keyID, actor uint) error

// 启动引导
UserCount(ctx) (int64, error)
BootstrapAdmin(ctx, username, password string) (*model.User, error)
```

角色以字符串常量（`admin/operator/readonly`）在 core 内传递，不 import 壳层 `internal/pkg/authz`（core 不能依赖壳）。core 在 `model` 定义 `RoleAdmin/RoleOperator/RoleReadonly` 与 `RoleRank`，服务层用它做钳制；壳层 `authz.ParseRole` 与之对齐，并加一条一致性测试防两套常量漂移。

## 7. 鉴权链路

### 7.1 中间件顺序

`ResolveAuthMiddleware()` 保持「自定义 Provider 优先」的既有语义：

1. 若壳层注册了 `AuthMiddlewareProvider` 且返回非 nil：**只走它**（内网 SSO 路径，行为不变）。
2. 否则按顺序尝试：
   a. **会话 Cookie**（`gf_session`）→ 校验会话 → 注入 Principal；
   b. **OIDC Bearer**（`Authorization: Bearer`）→ 校验 JWT → `EnsureExternalUser`（首次创建时用 `role_claim` 作为初始绑定，缺失用 `default_role`）→ 注入 Principal；后续角色以本地绑定为准，管理员改角色对 SSO 用户同样即时生效；
   c. **API Key**（`X-API-Key`）→ 环境变量 Key → DB Key → 注入 Principal；
   d. 全部失败 → 401。

公网壳的登录接口 `/api/v1/auth/login` 不进 `_apiMw()`（该组中间件含 AuthMiddleware），在 `CustomizedRegister` 里单独注册，只挂 `requestid.New()` + 限流。其余 `/api/v1/auth/*` 显式挂 `AuthMiddleware()`。

### 7.2 Principal

在 `internal/pkg/authz` 增加：

```go
type Principal struct {
    UserID      uint
    Username    string
    DisplayName string
    Role        Role
    Source      string // session|oidc|api_key|env_key|external
    SessionID   uint
    MustChange  bool
}
```

同时写入 Hertz `RequestContext`（handler 用）和 `ctx`（MCP/AI 工具用）。现有 `SetAuthUser/SetAuthRole` 保留为兼容写入口；`GetAuthUser` 在 Principal 存在时返回 `Username`。

自定义 Provider（内网 SSO）路径没有 Principal 时，`PrincipalFromRequest` 用 `GetAuthUser/GetAuthRole` 合成 `Source=external`、`UserID=0` 的 Principal，保证 `/auth/me` 与审计仍可用；这类身份不参与会话/CSRF，也不能被本地用户管理接口修改。

### 7.3 会话校验

每次请求按 `token_hash` 单查询 join `users` 与全局 `role_bindings`：

- 会话未吊销、`expires_at > now`、用户 `status=active` 才通过。
- 角色每次从绑定读取（不缓存在会话里）；OIDC 与 API Key 路径同样读绑定（OIDC 首次绑定 seed 见 7.1），因此**降权/停用立即生效**。
- `last_seen_at` 更新做节流：距上次更新 < 1 分钟则跳过写。
- 滑动过期：`expires_at = min(now+idleTTL, created_at+absTTL)`；写回仅在 `expires_at` 前移超过 1 分钟时发生。

### 7.4 CSRF

- 登录成功时同时下发 `gf_csrf`（非 HttpOnly，随机 16B base64url）与 `gf_session`（HttpOnly）。
- 会话来源的非 `GET/HEAD/OPTIONS` 请求必须带 `X-CSRF-Token`，与 `gf_csrf` 常量时间比较。
- API Key / OIDC / 自定义 Provider 来源豁免（它们不依赖浏览器自动携带的凭据）。
- 校验放在认证中间件内、业务 handler 之前；失败返回 403 并写审计（`auth.csrf_denied`），便于发现前端漏带。

### 7.5 强制改密

`users.must_change_password=true` 时，会话来源只允许访问：

- `GET /api/v1/auth/me`
- `POST /api/v1/auth/password`
- `POST /api/v1/auth/logout`
- `GET /api/v1/auth/sessions`（便于自查）

其余请求返回 403 + 业务码 `password_change_required`。API Key 来源不限制（避免打断自动化），但管理员重置时应同时吊销该用户的 Key。

### 7.6 登录限流

- 单实例内存令牌桶：`username|ip` 维度 5 次失败后指数退避（1s→2s→4s…上限 60s），15 分钟窗口；成功登录清零。
- 全局 `ip` 维度 30 次/分钟，防用户枚举。
- 多实例部署时限流是**每实例**的；E2 迁到 Redis 共享计数（文档明确此限制）。
- 被限流的请求不再写审计（避免日志放大），正常失败写 `auth.login` / `status=failed`。

## 8. HTTP API

统一走现有 `{code,data,message}` 信封。所有 DTO 不含 `password_hash`、`token_hash`、`key_hash`；API Key 明文只在创建/重置响应出现一次。

### 公共

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/v1/auth/login` | `{username,password}` → 设置 Cookie，返回 `{user,role,csrf_token,expires_at,must_change_password}` |

### 已认证（任意来源）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/auth/me` | 当前 Principal + 能力（read/write/manage） |
| POST | `/api/v1/auth/logout` | 吊销当前会话并清 Cookie；API Key 来源返回 204 无副作用 |
| POST | `/api/v1/auth/password` | `{current_password,new_password}`；成功后吊销其他会话 |
| GET | `/api/v1/auth/sessions` | 自己的会话列表（`current` 标记） |
| POST | `/api/v1/auth/sessions/:id/revoke` | 吊销自己的指定会话 |
| GET | `/api/v1/auth/keys` | 自己的 Key 列表（不含明文） |
| POST | `/api/v1/auth/keys` | `{name,role?,expires_at?}` → 明文只返回一次 |
| POST | `/api/v1/auth/keys/:id/revoke` | 吊销自己的 Key |

### 管理员

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/users` | 分页/搜索/状态过滤 |
| POST | `/api/v1/users` | `{username,display_name,email,password,role,must_change_password}` |
| PATCH | `/api/v1/users/:id` | 展示名/邮箱 |
| POST | `/api/v1/users/:id/role` | `{role}`，立即生效 |
| POST | `/api/v1/users/:id/status` | `{status: active\|disabled}`；禁用即吊销全部会话与 Key |
| POST | `/api/v1/users/:id/password/reset` | `{password?}`；空则生成并返回一次；强制下次改密；同时吊销全部会话与 Key |
| GET | `/api/v1/users/:id/sessions` | 管理员查看某用户会话 |
| POST | `/api/v1/users/:id/sessions/revoke-all` | 管理员全量吊销 |
| GET | `/api/v1/api-keys` | 管理员按 `user_id` 过滤查看（不含明文） |
| POST | `/api/v1/api-keys` | `{user_id,name,role?,expires_at?}`，为任意用户创建，明文只返回一次 |
| POST | `/api/v1/api-keys/:id/revoke` | 吊销任意 Key（离职回收） |

所有写操作写审计：

| action | 触发 |
|---|---|
| `auth.login` | 登录成功/失败 |
| `auth.logout` | 登出 |
| `auth.password.change` / `auth.password.reset` | 改密/重置 |
| `auth.session.revoke` | 会话吊销 |
| `user.create` / `user.update` / `user.role` / `user.status` | 用户管理 |
| `api_key.create` / `api_key.revoke` | Key 生命周期 |
| `auth.csrf_denied` | CSRF 校验失败 |

## 9. 安全细节

### 9.1 密码

- Argon2id：`time=1, memory=64MiB, threads=4, keyLen=32, salt=16B`，PHC 字符串存储。
- 策略：长度 12–128；不得等于用户名；不做复杂度硬性分类（长度优先，避免逼出 `Passw0rd!`）。
- 用户不存在时也执行一次固定参数 Argon2id 校验（dummy hash），减少时序差异。
- 改密需验证当前密码；管理员重置不需要旧密码但写审计。管理员重置生成的临时密码与新建用户的初始密码同样**只在响应中出现一次**。

### 9.2 令牌

- 会话 token：`crypto/rand` 32B，base64url；DB 只存 SHA-256。
- API Key：`gf_` + 32B base64url；DB 只存 SHA-256；明文只在创建响应出现一次。
- 比较使用 `crypto/subtle.ConstantTimeCompare`。
- 会话/ Key 吊销为条件更新（`revoked_at IS NULL`），并发吊销幂等。

### 9.3 Cookie

- `gf_session`: `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure=auto`（请求 TLS 或 `X-Forwarded-Proto: https` 时加）。
- `gf_csrf`: 非 HttpOnly（前端要读），其余同上。
- 不与 API Key 混用：浏览器带 Cookie 时以 Cookie 身份为准，避免「Cookie 只读 + Key 管理员」造成意外的权限叠加。

### 9.4 权限提升防护

- Key 的 `role` 在创建与**每次验证时**都钳制为不高于归属用户当前有效角色（Key 的 role 为空时直接继承），因此角色下调后旧 Key 不会保留旧权限。
- 管理员不能把系统**最后一个 active admin** 降权或停用（否则系统失去管理入口）；停用/降权前检查。
- 用户不能修改自己的角色/状态（只能走管理员接口）。

### 9.5 防枚举

- 登录失败统一 `invalid credentials`，不区分用户不存在/密码错/已禁用。
- 注册入口不存在（仅管理员建用户），避免公开注册面。

## 10. 审计

`recordAuditDetail` 改为从 Principal 取值：

- `Actor`：用户显示名 + `@` + 用户名（如 `张三@zhangsan`）；无用户行时回退 `api-key:<fp>` / `oidc:<sub>` / `external:<name>`。
- `ActorUserID`：Principal.UserID（环境 Key 映射到 bootstrap admin 时也有值）。
- `ActorSource`：`session|oidc|api_key|env_key|external|legacy`。
- `RequestID`：复用 `X-Request-ID`（`requestid.New()` 已注入 `/api` 组）。
- 登录失败也走 `RecordOperation`，`Status=failed`；`Detail` 只记原因分类，不记密码。

中间件层（CSRF/限流）不能 import handler 的未导出函数：在 handler 包暴露 `RecordSecurityEvent(c, action, resource, detail, status)`，内部复用 `recordAuditDetail`。明文密码、明文 API Key 永不进审计、日志或错误消息。

哈希链兼容见 5.5。增加一个跨版本回归测试：构造 v15 格式旧行 + v16 新行，`VerifyAuditChain` 全通过。

## 11. 前端

### 11.1 登录页

- 两个页签：**账号登录**（默认）/ **API Key**（旧方式，标注「兼容模式，建议迁移到账号」）。
- 账号登录成功：不把任何 token 写 localStorage；依赖 Cookie；内存里保存 user/role。
- API Key 模式：沿用现有 `authStore` 的 localStorage 行为，明确提示「仅建议脚本/临时使用」。

### 11.2 启动与守卫

- `main.ts` 启动时若本地无 user，调用 `/auth/me`：
  - 200 → 恢复登录态；
  - 401 → 清状态跳登录。
- 路由守卫改为 `requiresAuth` + `authStore.ready`（避免刷新瞬间误跳）。
- 新增 `useAuth()`：`canWrite` / `isAdmin` / `mustChangePassword`。
- `mustChangePassword` 时全局路由强制到「修改密码」页，改完再进主界面。

### 11.3 页面

| 页面 | 路由 | 可见性 |
|---|---|---|
| 用户管理 | `/settings/users` | admin |
| 我的 API Key | `/settings/api-keys` | 所有登录用户 |
| 我的会话 | `/settings/sessions` | 所有登录用户 |
| 修改密码 | `/settings/password` | 所有登录用户（强制改密时是主界面唯一可达页面） |

- 顶栏用户菜单：显示名、角色 badge、修改密码、会话、退出。
- 用户管理页：列表（搜索/状态）、新建、编辑、改角色、启用/禁用、重置密码（生成密码弹窗只显示一次）。
- 不做全站按钮级权限改造；E1 只对「危险/管理」按钮加 `v-if="auth.isAdmin"`，服务端始终兜底。

## 12. 配置与启动

### 12.1 Bootstrap（首个管理员）

壳层启动、core `NewService` 成功后：

1. `UserCount()==0`：
   - 读 `auth.bootstrap.password_env`（默认 `GIT_SYNC_BOOTSTRAP_ADMIN_PASSWORD`）；密码需通过 `password.min_length` 校验，不合格拒绝启动。
   - 有密码：创建 `bootstrap.admin_username`（默认 `admin`）+ admin 角色绑定，`must_change_password=true`。
   - 无密码且 `server.mode != release`：生成 24 字符随机密码，创建用户 + admin 绑定，**仅在启动日志打印一次**并警告。
   - 无密码且 `server.mode == release`：若已配置共享 API Key（存量部署升级），同样生成随机密码并警告（共享 Key 可登录）；否则**拒绝启动**，错误信息给出环境变量名。
2. `UserCount()>0`：跳过。环境变量主 Key **只**映射到 `source=bootstrap` 的管理员；该用户不存在或被停用时环境 Key 认证失败（fail-closed，不静默映射到其他管理员）。

### 12.2 配置样例

```yaml
# 与现有 auth.oidc 同段（壳层 overlay，不进 core）
auth:
  session:
    cookie_name: gf_session
    csrf_cookie_name: gf_csrf
    idle_ttl_minutes: 480     # 滑动过期
    absolute_ttl_hours: 168   # 绝对过期
    cookie_secure: auto       # auto | true | false
  login:
    max_failures: 5
    window_minutes: 15
    ip_per_minute: 30
  password:
    min_length: 12
    max_length: 128
  bootstrap:
    admin_username: admin
    password_env: GIT_SYNC_BOOTSTRAP_ADMIN_PASSWORD
  oidc: {}                    # 既有段保持不变
```

配置解析放壳层（`conf`/`corebridge.LoadShellConfig`），`AuthService` 接收 TTL 参数，不在 core 里读环境变量。

### 12.3 升级路径

1. 先升 core（v0.67.0）：迁移建表/补列；旧壳不受影响（新增表无人读写）。
2. 再升壳（v3.15.0）：启动时 bootstrap；旧 API Key 继续可用。
3. 推荐迁移步骤（写入 README 升级段）：
   - 用 bootstrap admin 登录 → 改密；
   - 为每个使用者/自动化创建独立 Key；
   - 移除共享 `server.api_key`（或降级为 readonly 应急）；
   - 观察 `operation_logs.actor_source` 中 `env_key` 占比降为 0 后收回共享 Key。

## 13. 测试与验收

### 13.1 自动化测试

core：

- `identity_service_test.go`：Argon2id round-trip；用户名校验；重复用户名；停用后认证失败；角色绑定有效角色取最高；最后一个 admin 不可降权。
- `session_test.go`：创建/校验/吊销；idle/absolute 过期；停用用户即时失效；`last_seen` 节流；并发吊销幂等。
- `api_key_test.go`：创建只返回一次明文；hash 校验；过期/吊销；role 不得高于 owner；last_used 节流。
- `migrate_test.go`：v16 在空库与 v15 存量库上均可执行；重复执行幂等。
- `operation_log_test.go`：旧格式行 + 新格式行混合链可验证；篡改新字段可检出。

壳层：

- `auth_test.go`：登录成功/失败；Cookie 属性；CSRF 缺失 403；登出后 401；强制改密拦截。
- `users_test.go`：admin 可建/停用/重置；operator 403；readonly 403；停用后该用户会话立即 401。
- `auth_hook_test.go`：Provider 优先；会话 > OIDC > API Key 的顺序；环境 Key 映射 admin；scoped Key 角色不变。
- `oidc_auth_test.go`：JIT 建用户、二次登录复用、disabled 用户拒绝。
- 前端：现有仓库没有单测框架（`frontend/package.json` 只有 dev/build），E1 不新增测试栈；以 `npm run build:check`（vue-tsc + vite build）与手工验收脚本为门禁。

### 13.2 手工验收脚本

| # | 场景 | 期望 |
|---|---|---|
| 1 | 空库启动（debug） | 日志出现一次性密码；用其登录后强制改密 |
| 2 | 空库启动（release，无 env） | 启动失败，错误含 env 名 |
| 3 | 两个浏览器分别登录 admin/operator | 各自独立会话；会话页可见两条 |
| 4 | admin 禁用 operator | operator 下一次请求 401；其 Key 立即失效 |
| 5 | admin 把 operator 降为 readonly | 无需重登，下一次写请求 403 |
| 6 | 旧共享 Key 调 `/api/v1/sync/tasks` | 仍 200；审计 `actor_source=env_key` |
| 7 | 会话 Cookie 发 POST 不带 CSRF | 403，审计 `auth.csrf_denied` |
| 8 | 伪造/过期会话 Cookie | 401，不泄露用户存在性 |
| 9 | 登录失败 6 次 | 第 6 次 429；审计有 5 条 failed |
| 10 | `GET /ops/audit-chain/verify` | 升级前后均返回 valid |

### 13.3 门禁

- `go vet ./...`、`gofmt -l`、`go test -race ./...`（core 与壳层）。
- 壳层 `golangci-lint run`（仓库已有 `.golangci.yml`）；core 无 lint 配置，以 `go vet` + `gofmt` 为准。
- 前端 `npm run build:check`（`vue-tsc` + `vite build`），不是只跑 `build`。
- 审计链兼容测试必须作为 core 发版门禁。

## 14. 发布顺序与兼容

| 组件 | 版本 | 内容 |
|---|---|---|
| git-ferry-core | v0.67.0 | 身份模型/仓储/服务/迁移 v16/审计字段 |
| git-ferry（壳） | v3.15.0 | 认证中间件/Cookie/CSRF/API/前端/配置 |
| git-ferry-intranet | 下一次 tag | 无需改代码；可选改为调用 `EnsureExternalUser` 落用户行 |

硬约束：**先发 core，再发壳**（壳依赖新符号）。发版前在本地用 `go.work` 三仓联调；CI 里 core 用 tag 而不是本地 replace。

## 15. 风险与缓解

| 风险 | 影响 | 缓解 |
|---|---|---|
| 每请求多一次 join 查询 | P99 上升 | 会话/Key 表按 hash 唯一索引；`last_seen` 写节流；发版前用 1k 会话基准测 |
| MySQL/SQLite DDL 差异 | 迁移失败 | v16 只用 `AutoMigrate` + `addColumnsIfMissing`（仓库既有跨库封装）；双后端迁移测试 |
| 反向代理下 Cookie 不生效 | 登录循环 | `cookie_secure: auto` 识别 `X-Forwarded-Proto`；README 写明代理头要求 |
| 旧共享 Key 长期不回收 | 企业审计不过 | 启动日志警告；审计 `env_key` 占比可视；README 升级清单 |
| 内网 Provider 与 Principal 不一致 | 内网审计无 user id | 兼容为 `external`；文档给出可选 `EnsureExternalUser` 接入方式 |
| 多实例登录限流不共享 | 暴力破解可绕过单实例 | 文档标注；E2 接 Redis 共享计数 |
| 强制改密只拦会话 | API Key 可绕过 | 管理员重置时同时吊销 Key；文档写明契约 |

## 16. 后续阶段边界

### E2 — 项目边界与作用域授权（摘要）

- `projects` 表 + `sync_tasks/repos/mirror_channels/history_channels/platforms/webhook_rules.project_id`（默认 0=Default 项目）。
- `groups` + `group_members`；`role_bindings.subject_type='group'`、`project_id>0`。
- `authz.Decide(principal, action, resource)`：HTTP 守卫、MCP、AI 工具三处同源；拒绝写审计。
- 前端项目切换器 + 项目/授权管理页；列表按项目过滤。
- 迁移：存量数据全部归 `Default` 项目；管理员默认全局 admin。

### E3 — 审批与合规闭环（摘要）

- `ForcePushApproval` 增加 `requested_by`，批准时强制 `approved_by != requested_by`；泛化为 `approval_requests`（type/payload/expiry）。
- 权限变更审计视图；季度 access review 报告（用户×项目×角色×最后使用）。
- 审计保留策略、合规导出（CSV/JSON）、拒绝事件统计。

## 附录 A：文件清单（预计）

**git-ferry-core**

- `model/identity.go`（User/RoleBinding/AuthSession/APIKey）
- `model/init.go`、`model/migrate.go`（v16）、`model/constants.go`、`model/operation_log.go`
- `repository/user_repository.go`、`role_binding_repository.go`、`auth_session_repository.go`、`api_key_repository.go`
- `service/identity_service.go`、`service/password.go`、`service/auth_janitor.go`、`service/service.go`
- 对应 `_test.go`

**git-ferry（壳）**

- `internal/pkg/authz/authz.go`（Principal/ctx）
- `biz/router/git_sync/auth_hook.go`、`csrf.go`
- `biz/handler/git_sync/auth.go`、`users.go`、`apikey.go`、`audit.go`、`oidc_auth.go`
- `biz/router/custom.go`
- `main.go`（bootstrap）
- `internal/corebridge/*`（类型透出）
- `frontend/src/stores/auth.ts`、`api/http.ts`、`views/login/Login.vue`
- `frontend/src/views/settings/Users.vue`、`APIKeys.vue`、`Sessions.vue`、`Password.vue`
- `frontend/src/components/layout/AppLayout.vue`、`router/index.ts`、`composables/useAuth.ts`
- `cmd/apidoc/auth.go` + `cmd/apidoc/main.go` 注册
- `conf/config.example.yaml`、`README.md`、`ARCHITECTURE.md`、`CHANGELOG.md`、`docs/design/README.md`

**git-ferry-intranet**

- 无必需改动；可选接入 `EnsureExternalUser`（另开小 PR）。

## 附录 B：明确拒绝的替代方案

| 方案 | 拒绝理由 |
|---|---|
| 身份表放壳层独立 DB | 与任务/审计分库，停用与吊销无法同事务；备份/恢复多一份状态 |
| 直接上多租户 | E1 就改全表边界，迁移风险大且当前无明确 SaaS 需求；E2 的 Project 已预留 |
| 只做审批表单不做身份 | 审批人仍是 `api-key:xxxx`，审计无法回答「谁批的」 |
| 引入 Keycloak/Ory 作为内置 IdP | 运维复杂度与镜像体积换不来当前收益；保留 OIDC/反代接入即可 |