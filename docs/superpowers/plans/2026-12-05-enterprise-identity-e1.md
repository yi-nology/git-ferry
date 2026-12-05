# 企业化 E1：身份与会话 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 GitFerry 从「共享 API Key + 3 个全局角色」升级为可多用户运维的身份底座：用户目录、本地登录与会话、API Key 生命周期、OIDC JIT、审计真实身份，且完全兼容存量部署。

**Architecture:** 身份数据（users/role_bindings/auth_sessions/api_keys）放 `git-ferry-core`（它持有唯一 DB 与版本化迁移）；壳层只负责认证传输（Cookie/CSRF/OIDC Bearer/登录限流）与路由守卫。角色仍是全局三角色，`role_bindings.project_id` 为 E2 项目作用域预留；MCP/AI 经 `ctx` 拿 Principal，资源级鉴权留给 E2。

**Tech Stack:** Go 1.27.4（Hertz + GORM + SQLite/MySQL）、`golang.org/x/crypto/argon2`、Vue 3 + Pinia + Axios、`requestid` 中间件、现有 `schema_migrations` 版本化迁移。

**Spec:** `docs/design/identity-and-access-design.md`

## Global Constraints

- **先 core 后壳**：core 新符号发布（或本地 `go.work` 联调）之后壳才能编译；CI 用 tag，不用本地 replace。
- **不修改已发布迁移**：只追加 `Version: 16`；模型登记进 `allModels` 与迁移缺一不可。
- **旧入口不回归**：环境变量主 Key、`SetScopedAPIKey`、内网 `AuthMiddlewareProvider`、OIDC HS256 Bearer 全部保持可用。
- **审计哈希链不可改算法**：`ComputeEntryHash` 只做条件扩展（旧行零值 → payload 与旧算法逐字节一致）。
- **角色常量单一来源**：core `model.Role*` 与壳层 `authz.Role*` 必须有值一致性测试。
- **密码/令牌纪律**：Argon2id PHC；会话 token 与 API Key 只存 SHA-256；明文只在创建/重置响应出现一次；不进日志与审计。
- **限流是每实例**：多实例共享计数留 E2（Redis），文档必须写明。
- **工作区约定**：用户未明确要求前不 `git commit`/`git push`；每个任务的 Commit 步骤改为 `git diff --stat` + 测试通过检查，收尾时统一询问是否提交。
- **测试命令**：core 在 `git-ferry-core` 目录跑；壳层在 `git-ferry` 目录跑；Go 1.27.4 已是默认 `go`。

---

## File Structure

**git-ferry-core**

| 文件 | 职责 |
|---|---|
| `model/identity.go` | User/RoleBinding/AuthSession/APIKey + 状态/来源/角色常量 + RoleRank/ClampRole |
| `model/operation_log.go` | 审计三字段 + 条件哈希扩展 |
| `model/constants.go` | 新增四张表名 |
| `model/init.go` | allModels 登记四个模型 |
| `model/migrate.go` | v16 建表/补列/补索引 |
| `repository/user_repository.go` | 用户查询/列表/更新/last_login |
| `repository/role_binding_repository.go` | 绑定 upsert/读取/active admin 计数 |
| `repository/auth_session_repository.go` | 会话 CRUD/校验 join/吊销/清理 |
| `repository/api_key_repository.go` | Key CRUD/按 hash 查/吊销/last_used |
| `service/password.go` | Argon2id PHC 生成/校验/策略/随机密码 |
| `service/identity_service.go` | 用户目录、角色、bootstrap、认证入口 |
| `service/session_service.go` | 会话创建/校验/吊销/改密 |
| `service/api_key_service.go` | Key 创建/校验/吊销 |
| `service/auth_janitor.go` | 过期会话清理 |
| `service/service.go` | Service 增 `auth *AuthService` 与 `Auth()` 访问器 + 装配 |
| `service/bootstrap.go` | `appRepositories` 增四个仓储 |

**git-ferry（壳）**

| 文件 | 职责 |
|---|---|
| `internal/pkg/authz/authz.go` | `Principal` + ctx/RequestContext 注入与读取 |
| `biz/router/git_sync/auth_hook.go` | Provider 优先 + 会话/OIDC/API Key 组合链 |
| `biz/handler/git_sync/auth_middleware.go` | 组合鉴权器 + 双提交 CSRF + 强制改密拦截 |
| `biz/handler/git_sync/login_limiter.go` | 单实例登录限流 |
| `biz/handler/git_sync/auth.go` | 登录/登出/me/改密/自己的会话 |
| `biz/handler/git_sync/users.go` | 用户管理与管理员会话接口 |
| `biz/handler/git_sync/apikey_http.go` |  DB Key 的自助与管理员接口 |
| `biz/handler/git_sync/audit.go` | 审计 Actor/ActorUserID/ActorSource/RequestID |
| `biz/handler/git_sync/oidc_auth.go` | JIT 用户映射 |
| `biz/handler/git_sync/identity.go` | 兼容 SetAuthUser/GetAuthUser |
| `biz/router/custom.go` | 公共登录路由 + `/api/v1/auth/*` + `/api/v1/users` + `/api/v1/api-keys` |
| `internal/corebridge/shellconfig.go` | `auth.session/login/password/bootstrap` 配置 |
| `main.go` | bootstrap 首管理员 + 配置注入 |
| `cmd/apidoc/auth.go` | 手写 OpenAPI 定义 |
| `cmd/apidoc/main.go` | 注册 auth 定义 |
| `frontend/src/stores/auth.ts` | 会话/API Key 双模式状态 |
| `frontend/src/api/http.ts` | `withCredentials` + CSRF + 401 |
| `frontend/src/views/login/Login.vue` | 账号/API Key 双页签 |
| `frontend/src/views/settings/Users.vue` | 用户管理 |
| `frontend/src/views/settings/APIKeys.vue` | 我的 Key / 管理员 Key |
| `frontend/src/views/settings/Sessions.vue` | 我的会话 |
| `frontend/src/views/settings/Password.vue` | 修改密码（强制改密落点） |
| `frontend/src/components/layout/AppLayout.vue` | 用户菜单/角色 badge |
| `frontend/src/router/index.ts` | ready 守卫 + 强制改密 |
| `frontend/src/composables/useAuth.ts` | canWrite/isAdmin/mustChange |

---

## Phase A — core 身份底座

### Task 1: 身份模型与迁移 v16

**Files:**
- Create: `git-ferry-core/model/identity.go`
- Modify: `git-ferry-core/model/constants.go`, `model/init.go`, `model/migrate.go`, `model/operation_log.go`, `model/migrate_test.go`
- Test: `git-ferry-core/model/identity_test.go`, `model/migrate_test.go`

**Interfaces:**
- Produces: `model.User`, `model.RoleBinding`, `model.AuthSession`, `model.APIKey`；`model.TableUsers/TableRoleBindings/TableAuthSessions/TableAPIKeys`；`model.RoleAdmin/RoleOperator/RoleReadonly`；`model.RoleRank(string) int`；`model.ClampRole(role, max string) string`；`model.UserStatusActive/Disabled`；`model.UserSourceLocal/OIDC/Bootstrap/External`。

- [ ] **Step 1: 写失败测试** — `model/identity_test.go`

```go
package model

import "testing"

func TestRoleRankAndClamp(t *testing.T) {
	if RoleRank(RoleAdmin) != 3 || RoleRank(RoleOperator) != 2 || RoleRank(RoleReadonly) != 1 || RoleRank("nope") != 0 {
		t.Fatalf("unexpected ranks: %d %d %d %d", RoleRank(RoleAdmin), RoleRank(RoleOperator), RoleRank(RoleReadonly), RoleRank("nope"))
	}
	if got := ClampRole(RoleAdmin, RoleReadonly); got != RoleReadonly {
		t.Fatalf("admin must clamp to readonly, got %s", got)
	}
	if got := ClampRole("nope", RoleOperator); got != RoleReadonly {
		t.Fatalf("invalid role must fall back readonly, got %s", got)
	}
	if got := ClampRole(RoleOperator, RoleAdmin); got != RoleOperator {
		t.Fatalf("operator under admin must stay operator, got %s", got)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./model -run TestRoleRankAndClamp -v`
Expected: FAIL（`undefined: RoleAdmin`）

- [ ] **Step 3: 写 `model/identity.go`**

```go
package model

import "time"

// 表名常量。
const (
	TableUsers        = "users"
	TableRoleBindings = "role_bindings"
	TableAuthSessions = "auth_sessions"
	TableAPIKeys      = "api_keys"
)

// 用户状态/来源。
const (
	UserStatusActive   = "active"
	UserStatusDisabled = "disabled"

	UserSourceLocal     = "local"
	UserSourceOIDC      = "oidc"
	UserSourceBootstrap = "bootstrap"
	UserSourceExternal  = "external"
)

// 角色（E1 全局三角色；E2 由 role_bindings.project_id 扩展作用域）。
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleReadonly = "readonly"
)

// RoleRank 角色强度；未知角色返回 0。
func RoleRank(role string) int {
	switch role {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	case RoleReadonly:
		return 1
	default:
		return 0
	}
}

// ClampRole 把 role 钳制到不高于 max；非法 role 回落 readonly。
func ClampRole(role, max string) string {
	if RoleRank(role) == 0 {
		return RoleReadonly
	}
	if RoleRank(role) > RoleRank(max) {
		return max
	}
	return role
}

type User struct {
	ID                 uint       `json:"id" gorm:"primaryKey"`
	Username           string     `json:"username" gorm:"size:64;uniqueIndex;not null"`
	DisplayName        string     `json:"display_name" gorm:"size:128;not null;default:''"`
	Email              string     `json:"email" gorm:"size:255;not null;default:'';index"`
	Source             string     `json:"source" gorm:"size:16;not null;default:'local';index"`
	ExternalID         *string    `json:"-" gorm:"size:255;uniqueIndex"`
	PasswordHash       string     `json:"-" gorm:"size:255;not null;default:''"`
	MustChangePassword bool       `json:"must_change_password" gorm:"not null;default:false"`
	Status             string     `json:"status" gorm:"size:16;not null;default:'active';index"`
	LastLoginAt        *time.Time `json:"last_login_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func (User) TableName() string { return TableUsers }

type RoleBinding struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	SubjectType string    `json:"subject_type" gorm:"size:16;not null;uniqueIndex:idx_role_subject_project"`
	SubjectID   uint      `json:"subject_id" gorm:"not null;uniqueIndex:idx_role_subject_project"`
	Role        string    `json:"role" gorm:"size:16;not null"`
	ProjectID   uint      `json:"project_id" gorm:"not null;default:0;index;uniqueIndex:idx_role_subject_project"`
	CreatedBy   uint      `json:"created_by" gorm:"not null;default:0"`
	CreatedAt   time.Time `json:"created_at"`
}

func (RoleBinding) TableName() string { return TableRoleBindings }

type AuthSession struct {
	ID         uint       `json:"id" gorm:"primaryKey"`
	TokenHash  string     `json:"-" gorm:"size:64;uniqueIndex;not null"`
	UserID     uint       `json:"user_id" gorm:"not null;index"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at" gorm:"index"`
	RevokedAt  *time.Time `json:"revoked_at"`
	IP         string     `json:"ip" gorm:"size:64"`
	UserAgent  string     `json:"user_agent" gorm:"size:512"`
}

func (AuthSession) TableName() string { return TableAuthSessions }

type APIKey struct {
	ID         uint       `json:"id" gorm:"primaryKey"`
	Name       string     `json:"name" gorm:"size:100;not null"`
	KeyHash    string     `json:"-" gorm:"size:64;uniqueIndex;not null"`
	Prefix     string     `json:"prefix" gorm:"size:16;not null"`
	UserID     uint       `json:"user_id" gorm:"not null;index"`
	Role       string     `json:"role" gorm:"size:16;not null;default:''"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	CreatedBy  uint       `json:"created_by" gorm:"not null;default:0"`
	CreatedAt  time.Time  `json:"created_at"`
}

func (APIKey) TableName() string { return TableAPIKeys }
```

- [ ] **Step 4: 登记模型与迁移**

`model/init.go` 的 `allModels` 末尾追加：

```go
	&User{},
	&RoleBinding{},
	&AuthSession{},
	&APIKey{},
```

`model/migrate.go` 的 `migrations` 末尾追加：

```go
	// v16 (2026-12-05, E1):身份与会话——用户、全局角色绑定、服务端会话、
	// DB API Key；operation_logs 补真实身份三列（旧行默认值，哈希链兼容）。
	{Version: 16, Name: "identity and sessions (users, roles, sessions, api keys)",
		Apply: func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(&User{}, &RoleBinding{}, &AuthSession{}, &APIKey{}); err != nil {
				return err
			}
			if err := addTableColumnsIfMissing(tx, TableOperationLogs, &OperationLog{}, map[string]string{
				"actor_user_id": "integer NOT NULL DEFAULT 0",
				"actor_source":  "varchar(16) NOT NULL DEFAULT ''",
				"request_id":    "varchar(64) NOT NULL DEFAULT ''",
			}); err != nil {
				return err
			}
			if !tx.Migrator().HasIndex(&OperationLog{}, "idx_operation_logs_actor_user_id") {
				if err := tx.Exec("CREATE INDEX idx_operation_logs_actor_user_id ON " +
					TableOperationLogs + " (actor_user_id)").Error; err != nil {
					return err
				}
			}
			return nil
		}},
```

`model/operation_log.go` 的 `OperationLog` 结构体新增：

```go
	// ActorUserID 稳定人员 id（0=旧数据/无用户行）。
	ActorUserID uint `json:"actor_user_id" gorm:"not null;default:0;index"`
	// ActorSource session|oidc|api_key|env_key|external|legacy。
	ActorSource string `json:"actor_source" gorm:"size:16;not null;default:''"`
	// RequestID 请求链路 id（X-Request-ID）。
	RequestID string `json:"request_id" gorm:"size:64;not null;default:''"`
```

`ComputeEntryHash` 的 payload 改为：

```go
	payload := map[string]any{
		"action":        e.Action,
		"resource_type": e.ResourceType,
		"resource_key":  e.ResourceKey,
		"resource":      e.Resource,
		"actor":         e.Actor,
		"ip":            e.IP,
		"status":        e.Status,
		"detail":        e.Detail,
		"created_at":    e.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	// v16 条件扩展：旧行三列为零值 ⇒ 不加键，重算结果与旧算法一致。
	if e.ActorUserID != 0 || e.ActorSource != "" || e.RequestID != "" {
		payload["actor_user_id"] = e.ActorUserID
		payload["actor_source"] = e.ActorSource
		payload["request_id"] = e.RequestID
	}
```

- [ ] **Step 5: 更新迁移测试**

`model/migrate_test.go` 的 `TestEnsureSchema_FreshInstallBaseline` 中把 `require.Len(t, rows, 15)` 改为 `16`，并追加断言：

```go
	assert.True(t, db.Migrator().HasTable(&User{}), "v16 迁移必须建 users")
	assert.True(t, db.Migrator().HasTable(&RoleBinding{}), "v16 迁移必须建 role_bindings")
	assert.True(t, db.Migrator().HasTable(&AuthSession{}), "v16 迁移必须建 auth_sessions")
	assert.True(t, db.Migrator().HasTable(&APIKey{}), "v16 迁移必须建 api_keys")
	assert.True(t, db.Migrator().HasColumn(&OperationLog{}, "actor_user_id"), "v16 迁移必须加 actor_user_id")
	assert.True(t, db.Migrator().HasColumn(&OperationLog{}, "actor_source"), "v16 迁移必须加 actor_source")
	assert.True(t, db.Migrator().HasColumn(&OperationLog{}, "request_id"), "v16 迁移必须加 request_id")
```

- [ ] **Step 6: 跑测试**

Run: `cd git-ferry-core && go test ./model -run 'TestRoleRankAndClamp|TestEnsureSchema' -v`
Expected: PASS；若其它测试断言迁移条数，逐一改为 16。

- [ ] **Step 7: 检查差异**

Run: `cd git-ferry-core && git diff --stat && gofmt -l model/`
Expected: 只含预期文件；`gofmt -l` 无输出。

### Task 2: Argon2id 密码原语

**Files:**
- Create: `git-ferry-core/service/password.go`
- Test: `git-ferry-core/service/password_test.go`

**Interfaces:**
- Produces: `HashPassword(password string) (string, error)`；`VerifyPassword(hash, password string) bool`；`ValidatePasswordPolicy(username, password string, minLen int) error`；`GeneratePassword() (string, error)`；`ErrPasswordPolicy`。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"strings"
	"testing"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("want PHC argon2id, got %q", h)
	}
	if !VerifyPassword(h, "correct horse battery staple") {
		t.Fatal("valid password must verify")
	}
	if VerifyPassword(h, "wrong password") {
		t.Fatal("wrong password must not verify")
	}
	if VerifyPassword("not-a-phc-hash", "whatever") {
		t.Fatal("malformed hash must not verify")
	}
}

func TestValidatePasswordPolicy(t *testing.T) {
	if err := ValidatePasswordPolicy("alice", strings.Repeat("x", 11), 12); err == nil {
		t.Fatal("11 chars must be rejected when min=12")
	}
	if err := ValidatePasswordPolicy("alice", "alice", 12); err == nil {
		t.Fatal("password equal to username must be rejected")
	}
	if err := ValidatePasswordPolicy("alice", strings.Repeat("x", 12), 12); err != nil {
		t.Fatalf("12 chars must pass: %v", err)
	}
}

func TestGeneratePassword(t *testing.T) {
	a, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GeneratePassword()
	if a == b || len(a) < 20 {
		t.Fatalf("generated passwords must be distinct and >=20 chars: %q %q", a, b)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./service -run 'TestPassword|TestValidatePassword|TestGeneratePassword' -v`
Expected: FAIL（undefined）

- [ ] **Step 3: 实现 `service/password.go`**

```go
package service

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

var ErrPasswordPolicy = errors.New("password policy violation")

const (
	argonTime    = 1
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func ValidatePasswordPolicy(username, password string, minLen int) error {
	if minLen <= 0 {
		minLen = 12
	}
	if len(password) < minLen {
		return fmt.Errorf("%w: 至少 %d 个字符", ErrPasswordPolicy, minLen)
	}
	if len(password) > 128 {
		return fmt.Errorf("%w: 最多 128 个字符", ErrPasswordPolicy)
	}
	if strings.EqualFold(password, username) {
		return fmt.Errorf("%w: 不能与用户名相同", ErrPasswordPolicy)
	}
	return nil
}

func GeneratePassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "gf-" + base64.RawURLEncoding.EncodeToString(b), nil
}
```

> 不要把 `strconv` 写进 import；上面的实现不需要它。

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./service -run 'TestPassword|TestValidatePassword|TestGeneratePassword' -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l service/password.go && git diff --stat`
Expected: 无格式问题。

### Task 3: 用户与角色仓储

**Files:**
- Create: `git-ferry-core/repository/user_repository.go`, `repository/role_binding_repository.go`
- Test: `git-ferry-core/repository/user_repository_test.go`, `repository/role_binding_repository_test.go`

**Interfaces:**
- Produces:
  - `UserRepository.Create(ctx, *model.User) error`
  - `UserRepository.GetByID(ctx, uint) (*model.User, error)`
  - `UserRepository.GetByUsername(ctx, string) (*model.User, error)`
  - `UserRepository.GetByExternalID(ctx, string) (*model.User, error)`
  - `UserRepository.Count(ctx) (int64, error)`
  - `UserRepository.List(ctx, UserFilter) ([]*model.User, int64, error)`
  - `UserRepository.Update(ctx, *model.User) error`
  - `UserRepository.UpdateFields(ctx, id uint, fields map[string]any) error`
  - `UserRepository.FindBootstrapAdmin(ctx) (*model.User, error)`
  - `UserRepository.TouchLastLogin(ctx, id uint, at time.Time) error`
  - `RoleBindingRepository.Upsert(ctx, *model.RoleBinding) error`
  - `RoleBindingRepository.GetGlobal(ctx, userID uint) (*model.RoleBinding, error)`
  - `RoleBindingRepository.CountActiveAdmins(ctx) (int64, error)`
  - `type UserFilter struct { Search, Status string; Offset, Limit int }`

- [ ] **Step 1: 写失败测试**

`user_repository_test.go`：

```go
package repository

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
)

func newIdentityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.RoleBinding{}))
	return db
}

func TestUserRepositoryCRUD(t *testing.T) {
	db := newIdentityDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	u := &model.User{Username: "alice", DisplayName: "Alice", Source: model.UserSourceLocal, Status: model.UserStatusActive}
	require.NoError(t, repo.Create(ctx, u))
	require.NotZero(t, u.ID)

	got, err := repo.GetByUsername(ctx, "alice")
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)

	_, err = repo.GetByUsername(ctx, "nobody")
	require.ErrorIs(t, err, ErrNotFound)

	n, err := repo.Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

func TestRoleBindingUpsertAndActiveAdmins(t *testing.T) {
	db := newIdentityDB(t)
	users := NewUserRepository(db)
	rb := NewRoleBindingRepository(db)
	ctx := context.Background()

	u := &model.User{Username: "admin", Source: model.UserSourceBootstrap, Status: model.UserStatusActive}
	require.NoError(t, users.Create(ctx, u))
	require.NoError(t, rb.Upsert(ctx, &model.RoleBinding{SubjectType: "user", SubjectID: u.ID, Role: model.RoleAdmin}))

	n, err := rb.CountActiveAdmins(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	// 二次 upsert 不新增行。
	require.NoError(t, rb.Upsert(ctx, &model.RoleBinding{SubjectType: "user", SubjectID: u.ID, Role: model.RoleOperator}))
	got, err := rb.GetGlobal(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, model.RoleOperator, got.Role)

	n, err = rb.CountActiveAdmins(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 0, n)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./repository -run 'TestUserRepositoryCRUD|TestRoleBindingUpsert' -v`
Expected: FAIL（undefined）

- [ ] **Step 3: 实现仓储**

`user_repository.go`：

```go
package repository

import (
	"context"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
)

type UserFilter struct {
	Search string
	Status string
	Offset int
	Limit  int
}

type UserRepository struct {
	base[model.User, uint]
}

func NewUserRepository(db *gorm.DB) *UserRepository {
	return &UserRepository{base: newBase[model.User, uint](db)}
}

func (r *UserRepository) Create(ctx context.Context, u *model.User) error {
	return r.create(ctx, u)
}

func (r *UserRepository) GetByID(ctx context.Context, id uint) (*model.User, error) {
	return r.getByID(ctx, id)
}

func (r *UserRepository) GetByUsername(ctx context.Context, username string) (*model.User, error) {
	return r.getByCondition(ctx, "username = ?", username)
}

func (r *UserRepository) GetByExternalID(ctx context.Context, externalID string) (*model.User, error) {
	return r.getByCondition(ctx, "external_id = ?", externalID)
}

func (r *UserRepository) Count(ctx context.Context) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.User{}).Count(&n).Error
	return n, err
}

func (r *UserRepository) List(ctx context.Context, f UserFilter) ([]*model.User, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.User{})
	if f.Search != "" {
		like := "%" + f.Search + "%"
		q = q.Where("username LIKE ? OR display_name LIKE ? OR email LIKE ?", like, like, like)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.User
	err := q.Order("id ASC").Offset(f.Offset).Limit(f.Limit).Find(&list).Error
	return list, total, err
}

func (r *UserRepository) Update(ctx context.Context, u *model.User) error {
	return r.update(ctx, u)
}

func (r *UserRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
	_, err := r.updateFields(ctx, id, fields)
	return err
}

func (r *UserRepository) FindBootstrapAdmin(ctx context.Context) (*model.User, error) {
	return r.getByCondition(ctx, "source = ? AND status = ? ORDER BY id ASC",
		model.UserSourceBootstrap, model.UserStatusActive)
}

func (r *UserRepository) TouchLastLogin(ctx context.Context, id uint, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).Update("last_login_at", at).Error
}
```

`role_binding_repository.go`：

```go
package repository

import (
	"context"

	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RoleBindingRepository struct {
	base[model.RoleBinding, uint]
}

func NewRoleBindingRepository(db *gorm.DB) *RoleBindingRepository {
	return &RoleBindingRepository{base: newBase[model.RoleBinding, uint](db)}
}

func (r *RoleBindingRepository) Upsert(ctx context.Context, b *model.RoleBinding) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "subject_type"}, {Name: "subject_id"}, {Name: "project_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"role"}),
	}).Create(b).Error
}

func (r *RoleBindingRepository) GetGlobal(ctx context.Context, userID uint) (*model.RoleBinding, error) {
	return r.getByCondition(ctx, "subject_type = ? AND subject_id = ? AND project_id = 0", "user", userID)
}

// CountActiveAdmins 统计 active 用户中全局 admin 的数量（最后管理员保护）。
func (r *RoleBindingRepository) CountActiveAdmins(ctx context.Context) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).
		Table(model.TableUsers+" AS u").
		Joins("JOIN "+model.TableRoleBindings+" AS rb ON rb.subject_id = u.id AND rb.subject_type = 'user' AND rb.project_id = 0").
		Where("u.status = ? AND rb.role = ?", model.UserStatusActive, model.RoleAdmin).
		Count(&n).Error
	return n, err
}
```

> `getByCondition` / `update` 是 `base` 的既有方法；若签名不匹配，按 `repository/base.go` 的实际方法调整（`getByCondition(ctx, query, args...)`）。

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./repository -run 'TestUserRepositoryCRUD|TestRoleBindingUpsert' -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l repository/ && git diff --stat`

### Task 4: 会话与 API Key 仓储

**Files:**
- Create: `git-ferry-core/repository/auth_session_repository.go`, `repository/api_key_repository.go`
- Test: `git-ferry-core/repository/auth_session_repository_test.go`, `repository/api_key_repository_test.go`

**Interfaces:**
- Produces:
  - `AuthSessionRepository.Create(ctx, *model.AuthSession) error`
  - `AuthSessionRepository.GetByID(ctx, uint) (*model.AuthSession, error)`
  - `AuthSessionRepository.GetByTokenHash(ctx, string) (*model.AuthSession, error)`
  - `AuthSessionRepository.Touch(ctx, id uint, lastSeen, expiresAt time.Time) error`
  - `AuthSessionRepository.Revoke(ctx, id uint) (bool, error)`
  - `AuthSessionRepository.RevokeByUser(ctx, userID, exceptID uint) (int64, error)`
  - `AuthSessionRepository.ListByUser(ctx, userID uint) ([]*model.AuthSession, error)`
  - `AuthSessionRepository.DeleteExpired(ctx, before time.Time) (int64, error)`
  - `APIKeyRepository.Create(ctx, *model.APIKey) error`
  - `APIKeyRepository.GetByID(ctx, uint) (*model.APIKey, error)`
  - `APIKeyRepository.GetByHash(ctx, string) (*model.APIKey, error)`
  - `APIKeyRepository.ListByUser(ctx, userID uint) ([]*model.APIKey, error)`
  - `APIKeyRepository.ListAll(ctx, userID uint) ([]*model.APIKey, error)`
  - `APIKeyRepository.Revoke(ctx, id uint) (bool, error)`
  - `APIKeyRepository.RevokeByUser(ctx, userID uint) (int64, error)`
  - `APIKeyRepository.TouchLastUsed(ctx, id uint, at time.Time) error`

- [ ] **Step 1: 写失败测试**

```go
package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
)

func TestAuthSessionLifecycle(t *testing.T) {
	db := newIdentityDB(t)
	require.NoError(t, db.AutoMigrate(&model.AuthSession{}))
	repo := NewAuthSessionRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	s := &model.AuthSession{TokenHash: "h1", UserID: 1, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	require.NoError(t, repo.Create(ctx, s))

	got, err := repo.GetByTokenHash(ctx, "h1")
	require.NoError(t, err)
	require.Equal(t, s.ID, got.ID)

	ok, err := repo.Revoke(ctx, s.ID)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = repo.Revoke(ctx, s.ID)
	require.NoError(t, err)
	require.False(t, ok, "second revoke is idempotent false")
}

func TestAPIKeyRevokeByUser(t *testing.T) {
	db := newIdentityDB(t)
	require.NoError(t, db.AutoMigrate(&model.APIKey{}))
	repo := NewAPIKeyRepository(db)
	ctx := context.Background()

	k := &model.APIKey{Name: "ci", KeyHash: "kh", Prefix: "gf_abc", UserID: 7}
	require.NoError(t, repo.Create(ctx, k))
	n, err := repo.RevokeByUser(ctx, 7)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	got, err := repo.GetByHash(ctx, "kh")
	require.NoError(t, err)
	require.NotNil(t, got.RevokedAt)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./repository -run 'TestAuthSessionLifecycle|TestAPIKeyRevokeByUser' -v`
Expected: FAIL

- [ ] **Step 3: 实现两个仓储**

`auth_session_repository.go`：

```go
package repository

import (
	"context"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
)

type AuthSessionRepository struct {
	base[model.AuthSession, uint]
}

func NewAuthSessionRepository(db *gorm.DB) *AuthSessionRepository {
	return &AuthSessionRepository{base: newBase[model.AuthSession, uint](db)}
}

func (r *AuthSessionRepository) Create(ctx context.Context, s *model.AuthSession) error {
	return r.create(ctx, s)
}

func (r *AuthSessionRepository) GetByID(ctx context.Context, id uint) (*model.AuthSession, error) {
	return r.getByID(ctx, id)
}

func (r *AuthSessionRepository) GetByTokenHash(ctx context.Context, hash string) (*model.AuthSession, error) {
	return r.getByCondition(ctx, "token_hash = ?", hash)
}

func (r *AuthSessionRepository) Touch(ctx context.Context, id uint, lastSeen, expiresAt time.Time) error {
	return r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("id = ?", id).
		Updates(map[string]any{"last_seen_at": lastSeen, "expires_at": expiresAt}).Error
}

func (r *AuthSessionRepository) Revoke(ctx context.Context, id uint) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.AuthSession{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", time.Now().UTC())
	return res.RowsAffected == 1, res.Error
}

func (r *AuthSessionRepository) RevokeByUser(ctx context.Context, userID, exceptID uint) (int64, error) {
	q := r.db.WithContext(ctx).Model(&model.AuthSession{}).
		Where("user_id = ? AND revoked_at IS NULL", userID)
	if exceptID != 0 {
		q = q.Where("id <> ?", exceptID)
	}
	res := q.Update("revoked_at", time.Now().UTC())
	return res.RowsAffected, res.Error
}

func (r *AuthSessionRepository) ListByUser(ctx context.Context, userID uint) ([]*model.AuthSession, error) {
	var list []*model.AuthSession
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("last_seen_at DESC").Find(&list).Error
	return list, err
}

func (r *AuthSessionRepository) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("expires_at < ? OR (revoked_at IS NOT NULL AND revoked_at < ?)", before, before).
		Delete(&model.AuthSession{})
	return res.RowsAffected, res.Error
}
```

`api_key_repository.go`：

```go
package repository

import (
	"context"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"gorm.io/gorm"
)

type APIKeyRepository struct {
	base[model.APIKey, uint]
}

func NewAPIKeyRepository(db *gorm.DB) *APIKeyRepository {
	return &APIKeyRepository{base: newBase[model.APIKey, uint](db)}
}

func (r *APIKeyRepository) Create(ctx context.Context, k *model.APIKey) error {
	return r.create(ctx, k)
}

func (r *APIKeyRepository) GetByID(ctx context.Context, id uint) (*model.APIKey, error) {
	return r.getByID(ctx, id)
}

func (r *APIKeyRepository) GetByHash(ctx context.Context, hash string) (*model.APIKey, error) {
	return r.getByCondition(ctx, "key_hash = ?", hash)
}

func (r *APIKeyRepository) ListByUser(ctx context.Context, userID uint) ([]*model.APIKey, error) {
	return r.list(ctx, "user_id = ?", userID)
}

func (r *APIKeyRepository) ListAll(ctx context.Context, userID uint) ([]*model.APIKey, error) {
	if userID != 0 {
		return r.list(ctx, "user_id = ?", userID)
	}
	return r.list(ctx)
}

func (r *APIKeyRepository) list(ctx context.Context, conds ...any) ([]*model.APIKey, error) {
	var list []*model.APIKey
	q := r.db.WithContext(ctx).Order("id DESC")
	if len(conds) > 0 {
		q = q.Where(conds[0], conds[1:]...)
	}
	err := q.Find(&list).Error
	return list, err
}

func (r *APIKeyRepository) Revoke(ctx context.Context, id uint) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.APIKey{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", time.Now().UTC())
	return res.RowsAffected == 1, res.Error
}

func (r *APIKeyRepository) RevokeByUser(ctx context.Context, userID uint) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.APIKey{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", time.Now().UTC())
	return res.RowsAffected, res.Error
}

func (r *APIKeyRepository) TouchLastUsed(ctx context.Context, id uint, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.APIKey{}).Where("id = ?", id).
		Update("last_used_at", at).Error
}
```

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./repository -run 'TestAuthSessionLifecycle|TestAPIKeyRevokeByUser' -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l repository/ && git diff --stat`

### Task 5: 用户目录、角色与 Bootstrap（AuthService 上半）

**Files:**
- Create: `git-ferry-core/service/identity_service.go`
- Test: `git-ferry-core/service/identity_service_test.go`

**Interfaces:**
- Produces:
  - `NewAuthService(db *gorm.DB) *AuthService`
  - `AuthService.Authenticate(ctx, username, password string) (*model.User, error)`
  - `AuthService.CreateUser(ctx, in CreateUserInput) (*model.User, error)`
  - `AuthService.UpdateUser(ctx, userID uint, in UpdateUserInput) (*model.User, error)`
  - `AuthService.SetUserStatus(ctx, userID uint, status string, actor uint) error`
  - `AuthService.SetUserRole(ctx, userID uint, role string, actor uint) error`
  - `AuthService.EffectiveRole(ctx, userID uint) (string, error)`
  - `AuthService.ListUsers(ctx, f repository.UserFilter) ([]*model.User, int64, error)`
  - `AuthService.GetUser(ctx, userID uint) (*model.User, error)`
  - `AuthService.UserCount(ctx) (int64, error)`
  - `AuthService.FindBootstrapAdmin(ctx) (*model.User, error)`
  - `AuthService.BootstrapAdmin(ctx, username, password string) (*model.User, error)`
  - `AuthService.EnsureExternalUser(ctx, source, issuer, subject, username, email, initialRole string) (*model.User, error)`
  - `type CreateUserInput struct { Username, DisplayName, Email, Password, Role string; MustChangePassword bool }`
  - `type UpdateUserInput struct { DisplayName, Email *string }`
  - 错误哨兵：`ErrInvalidCredentials`, `ErrUserExists`, `ErrUserNotFound`, `ErrLastAdmin`, `ErrBootstrapDone`, `ErrExternalIdentity`。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
	"gorm.io/gorm"
)

func newAuthTestService(t *testing.T) (*AuthService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.RoleBinding{}, &model.AuthSession{}, &model.APIKey{}))
	return NewAuthService(db), db
}

func TestBootstrapAdminThenAuthenticate(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()

	u, err := svc.BootstrapAdmin(ctx, "admin", "a-strong-password")
	require.NoError(t, err)
	require.Equal(t, model.UserSourceBootstrap, u.Source)
	require.True(t, u.MustChangePassword)

	got, err := svc.Authenticate(ctx, "ADMIN", "a-strong-password")
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)

	_, err = svc.Authenticate(ctx, "admin", "wrong")
	require.ErrorIs(t, err, ErrInvalidCredentials)

	_, err = svc.BootstrapAdmin(ctx, "admin2", "a-strong-password")
	require.ErrorIs(t, err, ErrBootstrapDone)
}

func TestCreateUserAndRoleGuards(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()
	admin, err := svc.BootstrapAdmin(ctx, "admin", "a-strong-password")
	require.NoError(t, err)

	op, err := svc.CreateUser(ctx, CreateUserInput{
		Username: "alice", DisplayName: "Alice", Password: "alice-password-1", Role: model.RoleOperator,
	})
	require.NoError(t, err)
	role, err := svc.EffectiveRole(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, model.RoleOperator, role)

	_, err = svc.CreateUser(ctx, CreateUserInput{Username: "alice", Password: "alice-password-1", Role: model.RoleReadonly})
	require.ErrorIs(t, err, ErrUserExists)

	// 最后一个 admin 不能降权/停用。
	require.ErrorIs(t, svc.SetUserRole(ctx, admin.ID, model.RoleReadonly, admin.ID), ErrLastAdmin)
	require.ErrorIs(t, svc.SetUserStatus(ctx, admin.ID, model.UserStatusDisabled, admin.ID), ErrLastAdmin)

	// 有第二个 admin 后可以降第一个。
	_, err = svc.SetUserRole(ctx, op.ID, model.RoleAdmin, admin.ID)
	require.NoError(t, err)
	require.NoError(t, svc.SetUserRole(ctx, admin.ID, model.RoleReadonly, op.ID))
}

func TestEnsureExternalUserIdempotent(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()

	a, err := svc.EnsureExternalUser(ctx, model.UserSourceOIDC, "https://idp", "sub-1", "Alice", "alice@example.com", model.RoleOperator)
	require.NoError(t, err)
	b, err := svc.EnsureExternalUser(ctx, model.UserSourceOIDC, "https://idp", "sub-1", "Alice", "alice@example.com", model.RoleAdmin)
	require.NoError(t, err)
	require.Equal(t, a.ID, b.ID)
	role, err := svc.EffectiveRole(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, model.RoleOperator, role, "existing binding must not be overwritten by later claim")
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./service -run 'TestBootstrapAdmin|TestCreateUser|TestEnsureExternal' -v`
Expected: FAIL

- [ ] **Step 3: 实现 `service/identity_service.go`**

```go
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
	"gorm.io/gorm"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidUsername    = errors.New("invalid username")
	ErrUserExists         = errors.New("user already exists")
	ErrUserNotFound       = errors.New("user not found")
	ErrLastAdmin          = errors.New("cannot remove the last active admin")
	ErrBootstrapDone      = errors.New("bootstrap skipped: users already exist")
	ErrExternalIdentity   = errors.New("external identity requires issuer and subject")
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{3,64}$`)

type CreateUserInput struct {
	Username           string
	DisplayName        string
	Email              string
	Password           string
	Role               string
	MustChangePassword bool
}

type UpdateUserInput struct {
	DisplayName *string
	Email       *string
}

type AuthService struct {
	db       *gorm.DB
	users    *repository.UserRepository
	roles    *repository.RoleBindingRepository
	sessions *repository.AuthSessionRepository
	keys     *repository.APIKeyRepository
}

func NewAuthService(db *gorm.DB) *AuthService {
	return &AuthService{
		db:       db,
		users:    repository.NewUserRepository(db),
		roles:    repository.NewRoleBindingRepository(db),
		sessions: repository.NewAuthSessionRepository(db),
		keys:     repository.NewAPIKeyRepository(db),
	}
}

func normalizeUsername(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func mapUserErr(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return ErrUserNotFound
	}
	return err
}

func (s *AuthService) Authenticate(ctx context.Context, username, password string) (*model.User, error) {
	u, err := s.users.GetByUsername(ctx, normalizeUsername(username))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			burnPasswordCheck(password)
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}
	if u.Status != model.UserStatusActive || u.PasswordHash == "" {
		burnPasswordCheck(password)
		return nil, ErrInvalidCredentials
	}
	if !VerifyPassword(u.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	now := time.Now().UTC()
	_ = s.users.TouchLastLogin(ctx, u.ID, now)
	u.LastLoginAt = &now
	return u, nil
}

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

func burnPasswordCheck(password string) {
	dummyHashOnce.Do(func() { dummyHash, _ = HashPassword("git-ferry-dummy-password") })
	if dummyHash != "" {
		VerifyPassword(dummyHash, password)
	}
}

func (s *AuthService) CreateUser(ctx context.Context, in CreateUserInput) (*model.User, error) {
	username := normalizeUsername(in.Username)
	if !usernamePattern.MatchString(username) {
		return nil, ErrInvalidUsername
	}
	if err := ValidatePasswordPolicy(username, in.Password, 12); err != nil {
		return nil, err
	}
	role := model.ClampRole(in.Role, model.RoleAdmin)
	if in.Role == "" {
		role = model.RoleReadonly
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	if _, err := s.users.GetByUsername(ctx, username); err == nil {
		return nil, ErrUserExists
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	u := &model.User{
		Username:           username,
		DisplayName:        strings.TrimSpace(in.DisplayName),
		Email:              strings.TrimSpace(in.Email),
		Source:             model.UserSourceLocal,
		PasswordHash:       hash,
		MustChangePassword: in.MustChangePassword,
		Status:             model.UserStatusActive,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		return tx.Create(&model.RoleBinding{
			SubjectType: "user", SubjectID: u.ID, Role: role,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *AuthService) UpdateUser(ctx context.Context, userID uint, in UpdateUserInput) (*model.User, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, mapUserErr(err)
	}
	if in.DisplayName != nil {
		u.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.Email != nil {
		u.Email = strings.TrimSpace(*in.Email)
	}
	if err := s.users.Update(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *AuthService) SetUserStatus(ctx context.Context, userID uint, status string, actor uint) error {
	if status != model.UserStatusActive && status != model.UserStatusDisabled {
		return errors.New("invalid user status")
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return mapUserErr(err)
	}
	if u.Status == status {
		return nil
	}
	if status == model.UserStatusDisabled {
		role, _ := s.EffectiveRole(ctx, userID)
		if role == model.RoleAdmin {
			n, err := s.roles.CountActiveAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return ErrLastAdmin
			}
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", userID).Update("status", status).Error; err != nil {
			return err
		}
		if status != model.UserStatusDisabled {
			return nil
		}
		if err := tx.Model(&model.AuthSession{}).
			Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", time.Now().UTC()).Error; err != nil {
			return err
		}
		return tx.Model(&model.APIKey{}).
			Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", time.Now().UTC()).Error
	})
}

func (s *AuthService) SetUserRole(ctx context.Context, userID uint, role string, actor uint) error {
	if model.RoleRank(role) == 0 {
		return errors.New("invalid role")
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return mapUserErr(err)
	}
	old, _ := s.EffectiveRole(ctx, userID)
	if u.Status == model.UserStatusActive && old == model.RoleAdmin && role != model.RoleAdmin {
		n, err := s.roles.CountActiveAdmins(ctx)
		if err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastAdmin
		}
	}
	return s.roles.Upsert(ctx, &model.RoleBinding{
		SubjectType: "user", SubjectID: userID, Role: role, CreatedBy: actor,
	})
}

func (s *AuthService) EffectiveRole(ctx context.Context, userID uint) (string, error) {
	b, err := s.roles.GetGlobal(ctx, userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return model.RoleReadonly, nil
		}
		return "", err
	}
	if model.RoleRank(b.Role) == 0 {
		return model.RoleReadonly, nil
	}
	return b.Role, nil
}

func (s *AuthService) ListUsers(ctx context.Context, f repository.UserFilter) ([]*model.User, int64, error) {
	return s.users.List(ctx, f)
}

func (s *AuthService) GetUser(ctx context.Context, userID uint) (*model.User, error) {
	u, err := s.users.GetByID(ctx, userID)
	return u, mapUserErr(err)
}

func (s *AuthService) UserCount(ctx context.Context) (int64, error) {
	return s.users.Count(ctx)
}

func (s *AuthService) FindBootstrapAdmin(ctx context.Context) (*model.User, error) {
	u, err := s.users.FindBootstrapAdmin(ctx)
	return u, mapUserErr(err)
}

func (s *AuthService) BootstrapAdmin(ctx context.Context, username, password string) (*model.User, error) {
	n, err := s.users.Count(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrBootstrapDone
	}
	u, err := s.CreateUser(ctx, CreateUserInput{
		Username: username, DisplayName: "Administrator", Password: password,
		Role: model.RoleAdmin, MustChangePassword: true,
	})
	if err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).
		Update("source", model.UserSourceBootstrap).Error; err != nil {
		return nil, err
	}
	u.Source = model.UserSourceBootstrap
	return u, nil
}

func sanitizeUsername(s string) string {
	s = normalizeUsername(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), ".-_")
	if len(out) < 3 {
		return "sso"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

func (s *AuthService) uniqueUsername(ctx context.Context, base, externalID string) (string, error) {
	candidate := base
	for i := 0; i < 100; i++ {
		_, err := s.users.GetByUsername(ctx, candidate)
		if errors.Is(err, repository.ErrNotFound) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		h := sha256.Sum256([]byte(externalID))
		suffix := hex.EncodeToString(h[:])[:6]
		if i == 0 {
			candidate = base + "-" + suffix
		} else {
			candidate = base + "-" + suffix + "-" + strconv.Itoa(i)
		}
		if len(candidate) > 64 {
			candidate = candidate[:64]
		}
	}
	return "", ErrUserExists
}

func (s *AuthService) EnsureExternalUser(ctx context.Context, source, issuer, subject, username, email, initialRole string) (*model.User, error) {
	if issuer == "" || subject == "" {
		return nil, ErrExternalIdentity
	}
	extID := issuer + "|" + subject
	if u, err := s.users.GetByExternalID(ctx, extID); err == nil {
		return u, nil
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	uname, err := s.uniqueUsername(ctx, sanitizeUsername(username), extID)
	if err != nil {
		return nil, err
	}
	role := initialRole
	if model.RoleRank(role) == 0 {
		role = model.RoleReadonly
	}
	u := &model.User{
		Username: uname, DisplayName: strings.TrimSpace(username), Email: strings.TrimSpace(email),
		Source: source, ExternalID: &extID, Status: model.UserStatusActive,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		return tx.Create(&model.RoleBinding{SubjectType: "user", SubjectID: u.ID, Role: role}).Error
	})
	if err != nil {
		// 并发 JIT：外部身份唯一索引命中 → 回读已存在用户。
		if existing, gerr := s.users.GetByExternalID(ctx, extID); gerr == nil {
			return existing, nil
		}
		return nil, err
	}
	return u, nil
}
```

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./service -run 'TestBootstrapAdmin|TestCreateUser|TestEnsureExternal' -v`
Expected: PASS（若 unique 错误文案因 sqlite 不同，改为“先查重再创建，并捕获唯一冲突”双保险）

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l service/identity_service.go && git diff --stat`

### Task 6: 会话、改密与 Janitor（AuthService 中半）

**Files:**
- Create: `git-ferry-core/service/session_service.go`, `service/auth_janitor.go`
- Test: `git-ferry-core/service/session_service_test.go`

**Interfaces:**
- Produces:
  - `AuthService.CreateSession(ctx, userID uint, ip, ua string, idleTTL, absTTL time.Duration) (token string, sess *model.AuthSession, err error)`
  - `AuthService.ValidateSession(ctx, token string, idleTTL, absTTL time.Duration) (*model.User, string, *model.AuthSession, error)`
  - `AuthService.RevokeSession(ctx, sessionID, actorID uint, admin bool) error`
  - `AuthService.RevokeUserSessions(ctx, userID, exceptID uint) (int64, error)`
  - `AuthService.ListSessions(ctx, userID uint) ([]*model.AuthSession, error)`
  - `AuthService.ChangePassword(ctx, userID uint, current, next string) error`
  - `AuthService.ResetPassword(ctx, userID uint, next string, mustChange bool) (string, error)`
  - `AuthService.CleanupExpiredSessions(ctx, grace time.Duration) (int64, error)`
  - 错误哨兵：`ErrInvalidSession`, `ErrSessionNotFound`, `ErrSessionForbidden`。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
)

func TestSessionLifecycle(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()
	u, err := svc.BootstrapAdmin(ctx, "admin", "a-strong-password")
	require.NoError(t, err)

	token, sess, err := svc.CreateSession(ctx, u.ID, "127.0.0.1", "test", 8*time.Hour, 168*time.Hour)
	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.NotEmpty(t, sess.TokenHash)

	got, role, gotSess, err := svc.ValidateSession(ctx, token, 8*time.Hour, 168*time.Hour)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	require.Equal(t, model.RoleAdmin, role)
	require.Equal(t, sess.ID, gotSess.ID)

	_, _, _, err = svc.ValidateSession(ctx, "bogus", 8*time.Hour, 168*time.Hour)
	require.ErrorIs(t, err, ErrInvalidSession)

	require.NoError(t, svc.RevokeSession(ctx, sess.ID, u.ID, false))
	_, _, _, err = svc.ValidateSession(ctx, token, 8*time.Hour, 168*time.Hour)
	require.ErrorIs(t, err, ErrInvalidSession)
}

func TestSessionExpiryAndDisable(t *testing.T) {
	svc, db := newAuthTestService(t)
	ctx := context.Background()
	u, err := svc.CreateUser(ctx, CreateUserInput{Username: "bob", Password: "bob-password-1", Role: model.RoleOperator})
	require.NoError(t, err)

	token, _, err := svc.CreateSession(ctx, u.ID, "ip", "ua", time.Hour, time.Hour)
	require.NoError(t, err)

	require.NoError(t, db.Model(&model.User{}).Where("id = ?", u.ID).Update("status", model.UserStatusDisabled).Error)
	_, _, _, err = svc.ValidateSession(ctx, token, time.Hour, time.Hour)
	require.ErrorIs(t, err, ErrInvalidSession)
}

func TestChangeAndResetPassword(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()
	u, err := svc.CreateUser(ctx, CreateUserInput{Username: "carol", Password: "carol-password-1"})
	require.NoError(t, err)

	require.NoError(t, svc.ChangePassword(ctx, u.ID, "carol-password-1", "carol-password-2"))
	_, err = svc.Authenticate(ctx, "carol", "carol-password-1")
	require.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = svc.Authenticate(ctx, "carol", "carol-password-2")
	require.NoError(t, err)

	plain, err := svc.ResetPassword(ctx, u.ID, "", true)
	require.NoError(t, err)
	require.NotEmpty(t, plain)
	_, err = svc.Authenticate(ctx, "carol", plain)
	require.NoError(t, err)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./service -run 'TestSession|TestChangeAndReset' -v`
Expected: FAIL

- [ ] **Step 3: 实现 `service/session_service.go`**

```go
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
	"gorm.io/gorm"
)

var (
	ErrInvalidSession  = errors.New("invalid session")
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionForbidden = errors.New("session does not belong to actor")
)

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *AuthService) CreateSession(ctx context.Context, userID uint, ip, ua string, idleTTL, absTTL time.Duration) (string, *model.AuthSession, error) {
	token, err := newSessionToken()
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UTC()
	expires := now.Add(idleTTL)
	if abs := now.Add(absTTL); abs.Before(expires) {
		expires = abs
	}
	sess := &model.AuthSession{
		TokenHash: tokenHash(token), UserID: userID,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: expires,
		IP: ip, UserAgent: truncate(ua, 512),
	}
	if err := s.sessions.Create(ctx, sess); err != nil {
		return "", nil, err
	}
	return token, sess, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (s *AuthService) ValidateSession(ctx context.Context, token string, idleTTL, absTTL time.Duration) (*model.User, string, *model.AuthSession, error) {
	sess, err := s.sessions.GetByTokenHash(ctx, tokenHash(token))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, "", nil, ErrInvalidSession
		}
		return nil, "", nil, err
	}
	now := time.Now().UTC()
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(now) {
		return nil, "", nil, ErrInvalidSession
	}
	u, err := s.users.GetByID(ctx, sess.UserID)
	if err != nil || u.Status != model.UserStatusActive {
		return nil, "", nil, ErrInvalidSession
	}
	role, err := s.EffectiveRole(ctx, u.ID)
	if err != nil {
		return nil, "", nil, err
	}
	// 滑动过期 + last_seen 节流：变化不足 1 分钟不写。
	newExpires := now.Add(idleTTL)
	if abs := sess.CreatedAt.Add(absTTL); abs.Before(newExpires) {
		newExpires = abs
	}
	if now.Sub(sess.LastSeenAt) >= time.Minute || newExpires.Sub(sess.ExpiresAt) >= time.Minute {
		_ = s.sessions.Touch(ctx, sess.ID, now, newExpires)
		sess.LastSeenAt = now
		sess.ExpiresAt = newExpires
	}
	return u, role, sess, nil
}

func (s *AuthService) RevokeSession(ctx context.Context, sessionID, actorID uint, admin bool) error {
	sess, err := s.sessions.GetByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrSessionNotFound
		}
		return err
	}
	if !admin && sess.UserID != actorID {
		return ErrSessionForbidden
	}
	_, err = s.sessions.Revoke(ctx, sessionID)
	return err
}

func (s *AuthService) RevokeUserSessions(ctx context.Context, userID, exceptID uint) (int64, error) {
	return s.sessions.RevokeByUser(ctx, userID, exceptID)
}

func (s *AuthService) ListSessions(ctx context.Context, userID uint) ([]*model.AuthSession, error) {
	return s.sessions.ListByUser(ctx, userID)
}

func (s *AuthService) ChangePassword(ctx context.Context, userID uint, current, next string) error {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return mapUserErr(err)
	}
	if u.PasswordHash == "" || !VerifyPassword(u.PasswordHash, current) {
		return ErrInvalidCredentials
	}
	if err := ValidatePasswordPolicy(u.Username, next, 12); err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	return s.users.UpdateFields(ctx, userID, map[string]any{
		"password_hash": hash, "must_change_password": false,
	})
}

func (s *AuthService) ResetPassword(ctx context.Context, userID uint, next string, mustChange bool) (string, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return "", mapUserErr(err)
	}
	plain := next
	if plain == "" {
		plain, err = GeneratePassword()
		if err != nil {
			return "", err
		}
	}
	if err := ValidatePasswordPolicy(u.Username, plain, 12); err != nil {
		return "", err
	}
	hash, err := HashPassword(plain)
	if err != nil {
		return "", err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
			"password_hash": hash, "must_change_password": mustChange,
		}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.AuthSession{}).Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", time.Now().UTC()).Error; err != nil {
			return err
		}
		return tx.Model(&model.APIKey{}).Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", time.Now().UTC()).Error
	})
	if err != nil {
		return "", err
	}
	if next != "" {
		return "", nil
	}
	return plain, nil
}

func (s *AuthService) CleanupExpiredSessions(ctx context.Context, grace time.Duration) (int64, error) {
	return s.sessions.DeleteExpired(ctx, time.Now().UTC().Add(-grace))
}
```

> `s.users.UpdateFields` 是 `base` 的 `updateFields`，需要 `UserRepository` 暴露包装方法（Task 3 没写）。补：
> ```go
> func (r *UserRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
> 	_, err := r.updateFields(ctx, id, fields)
> 	return err
> }
> ```
> 同时 `sessions.GetByID` 需要 `AuthSessionRepository.GetByID` 包装（`return r.getByID(ctx,id)`）。

- [ ] **Step 4: 实现 `service/auth_janitor.go`**

```go
package service

import (
	"context"
	"time"

	"github.com/oekit/logx"
)

const authJanitorInterval = 24 * time.Hour
const authSessionRetention = 7 * 24 * time.Hour

// startAuthJanitor 随 Service 生命周期清理过期/已吊销会话。
func (s *Service) startAuthJanitor(ctx context.Context) {
	if s.auth == nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(authJanitorInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := s.auth.CleanupExpiredSessions(ctx, authSessionRetention); err != nil {
					logx.Warn("auth session janitor failed", "error", err)
				} else if n > 0 {
					logx.Info("auth session janitor removed sessions", "count", n)
				}
			}
		}
	}()
}
```

- [ ] **Step 5: 跑测试**

Run: `cd git-ferry-core && go test ./service -run 'TestSession|TestChangeAndReset' -v`
Expected: PASS

- [ ] **Step 6: 检查差异**

Run: `cd git-ferry-core && gofmt -l service/ && git diff --stat`

### Task 7: API Key 生命周期（AuthService 下半）

**Files:**
- Create: `git-ferry-core/service/api_key_service.go`
- Test: `git-ferry-core/service/api_key_service_test.go`

**Interfaces:**
- Produces:
  - `AuthService.CreateAPIKey(ctx, ownerID uint, name, role string, expiresAt *time.Time, actor uint) (plain string, key *model.APIKey, err error)`
  - `AuthService.VerifyAPIKey(ctx, plain string) (*model.User, string, *model.APIKey, error)`
  - `AuthService.ListAPIKeys(ctx, ownerID uint, all bool) ([]*model.APIKey, error)`
  - `AuthService.RevokeAPIKey(ctx, keyID, actorID uint, admin bool) error`
  - 错误：`ErrAPIKeyNotFound`、`ErrAPIKeyForbidden`。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
)

func TestAPIKeyLifecycle(t *testing.T) {
	svc, _ := newAuthTestService(t)
	ctx := context.Background()
	u, err := svc.CreateUser(ctx, CreateUserInput{Username: "dave", Password: "dave-password-1", Role: model.RoleOperator})
	require.NoError(t, err)

	plain, key, err := svc.CreateAPIKey(ctx, u.ID, "ci", "", nil, u.ID)
	require.NoError(t, err)
	require.NotEmpty(t, plain)
	require.Contains(t, plain, "gf_")
	require.NotEqual(t, plain, key.KeyHash)

	got, role, gotKey, err := svc.VerifyAPIKey(ctx, plain)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	require.Equal(t, model.RoleOperator, role)
	require.Equal(t, key.ID, gotKey.ID)

	// role 不能高于 owner；owner 降权后旧 key 跟着降。
	_, _, err = svc.CreateAPIKey(ctx, u.ID, "too-high", model.RoleAdmin, nil, u.ID)
	require.Error(t, err)

	expired := time.Now().Add(-time.Minute)
	expiredPlain, _, err := svc.CreateAPIKey(ctx, u.ID, "expired", "", &expired, u.ID)
	require.NoError(t, err)
	_, _, _, err = svc.VerifyAPIKey(ctx, expiredPlain)
	require.ErrorIs(t, err, ErrInvalidAPIKey)

	require.NoError(t, svc.RevokeAPIKey(ctx, key.ID, u.ID, false))
	_, _, _, err = svc.VerifyAPIKey(ctx, plain)
	require.ErrorIs(t, err, ErrInvalidAPIKey)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./service -run TestAPIKeyLifecycle -v`
Expected: FAIL

- [ ] **Step 3: 实现 `service/api_key_service.go`**

```go
package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/repository"
)

var (
	ErrInvalidAPIKey  = errors.New("invalid api key")
	ErrAPIKeyNotFound = errors.New("api key not found")
	ErrAPIKeyForbidden = errors.New("api key does not belong to actor")
)

func newAPIKeyPlain() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "gf_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *AuthService) CreateAPIKey(ctx context.Context, ownerID uint, name, role string, expiresAt *time.Time, actor uint) (string, *model.APIKey, error) {
	owner, err := s.users.GetByID(ctx, ownerID)
	if err != nil {
		return "", nil, mapUserErr(err)
	}
	if owner.Status != model.UserStatusActive {
		return "", nil, ErrInvalidAPIKey
	}
	ownerRole, err := s.EffectiveRole(ctx, ownerID)
	if err != nil {
		return "", nil, err
	}
	if role == "" {
		role = ownerRole
	}
	if model.RoleRank(role) > model.RoleRank(ownerRole) {
		return "", nil, errors.New("api key role cannot exceed owner role")
	}
	if name = strings.TrimSpace(name); name == "" {
		return "", nil, errors.New("api key name is required")
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return "", nil, errors.New("api key expiry must be in the future")
	}
	plain, err := newAPIKeyPlain()
	if err != nil {
		return "", nil, err
	}
	key := &model.APIKey{
		Name: name, KeyHash: tokenHash(plain), Prefix: plain[:10],
		UserID: ownerID, Role: role, ExpiresAt: expiresAt, CreatedBy: actor,
	}
	if err := s.keys.Create(ctx, key); err != nil {
		return "", nil, err
	}
	return plain, key, nil
}

func (s *AuthService) VerifyAPIKey(ctx context.Context, plain string) (*model.User, string, *model.APIKey, error) {
	if !strings.HasPrefix(plain, "gf_") {
		return nil, "", nil, ErrInvalidAPIKey
	}
	key, err := s.keys.GetByHash(ctx, tokenHash(plain))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, "", nil, ErrInvalidAPIKey
		}
		return nil, "", nil, err
	}
	now := time.Now().UTC()
	if key.RevokedAt != nil || (key.ExpiresAt != nil && !key.ExpiresAt.After(now)) {
		return nil, "", nil, ErrInvalidAPIKey
	}
	u, err := s.users.GetByID(ctx, key.UserID)
	if err != nil || u.Status != model.UserStatusActive {
		return nil, "", nil, ErrInvalidAPIKey
	}
	ownerRole, err := s.EffectiveRole(ctx, u.ID)
	if err != nil {
		return nil, "", nil, err
	}
	role := model.ClampRole(key.Role, ownerRole)
	if key.LastUsedAt == nil || now.Sub(*key.LastUsedAt) >= time.Minute {
		_ = s.keys.TouchLastUsed(ctx, key.ID, now)
		key.LastUsedAt = &now
	}
	return u, role, key, nil
}

func (s *AuthService) ListAPIKeys(ctx context.Context, ownerID uint, all bool) ([]*model.APIKey, error) {
	if all {
		return s.keys.ListAll(ctx, ownerID)
	}
	return s.keys.ListByUser(ctx, ownerID)
}

func (s *AuthService) RevokeAPIKey(ctx context.Context, keyID, actorID uint, admin bool) error {
	key, err := s.keys.GetByID(ctx, keyID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrAPIKeyNotFound
		}
		return err
	}
	if !admin && key.UserID != actorID {
		return ErrAPIKeyForbidden
	}
	_, err = s.keys.Revoke(ctx, keyID)
	return err
}
```

> 补 `APIKeyRepository.GetByID` 与 `AuthSessionRepository.GetByID` 包装，以及 `UserRepository.UpdateFields`。

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./service -run TestAPIKeyLifecycle -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l service/ && git diff --stat`

### Task 8: 审计真实身份与哈希链兼容

**Files:**
- Modify: `git-ferry-core/model/operation_log.go`（Task 1 已改结构体与哈希；本任务补测试）
- Test: `git-ferry-core/model/operation_log_test.go`
- Modify: `git-ferry-core/repository/operation_log_repository.go`（新增 ActorUserID 过滤，可选）

**Interfaces:**
- Produces: 旧格式行与 v16 行混合链可验证；篡改新字段可检出。

- [ ] **Step 1: 写失败测试**（追加到现有测试文件）

```go
func TestComputeEntryHash_LegacyCompatibility(t *testing.T) {
	old := &OperationLog{
		Action: "create", ResourceType: "repo", ResourceKey: "r1", Resource: "创建 r1",
		Actor: "admin", IP: "127.0.0.1", Status: "success",
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	// 旧算法：payload 不含 v16 三键。
	legacy := func(e *OperationLog) string {
		payload, _ := json.Marshal(map[string]any{
			"action": e.Action, "resource_type": e.ResourceType, "resource_key": e.ResourceKey,
			"resource": e.Resource, "actor": e.Actor, "ip": e.IP, "status": e.Status,
			"detail": e.Detail, "created_at": e.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
		h := sha256.Sum256(payload)
		return hex.EncodeToString(h[:])
	}
	old.EntryHash = legacy(old)

	neo := &OperationLog{
		Action: "login", ResourceType: "user", ResourceKey: "alice", Resource: "登录",
		Actor: "Alice@alice", IP: "10.0.0.1", Status: "success",
		ActorUserID: 7, ActorSource: "session", RequestID: "req-1",
		CreatedAt: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
	}
	neo.PrevHash = old.EntryHash
	neo.EntryHash = ComputeEntryHash(old.EntryHash, neo)

	// 混合链：逐条重算必须都匹配。
	prev := ""
	for _, e := range []*OperationLog{old, neo} {
		if e.PrevHash != prev {
			t.Fatalf("prev mismatch at %d", e.ID)
		}
		if got := ComputeEntryHash(e.PrevHash, e); got != e.EntryHash {
			t.Fatalf("hash mismatch at %s", e.Action)
		}
		prev = e.EntryHash
	}

	// 篡改新字段必须检出。
	neo.ActorUserID = 99
	if ComputeEntryHash(neo.PrevHash, neo) == neo.EntryHash {
		t.Fatal("tampered actor_user_id must change hash")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd git-ferry-core && go test ./model -run TestComputeEntryHash_LegacyCompatibility -v`
Expected: FAIL（若 Task 1 已实现条件扩展则直接 PASS；先确认旧算法用例失败再改）

- [ ] **Step 3: 修正实现（若需要）**

确保 `ComputeEntryHash` 按 Task 1 的条件扩展实现；旧行（三列零值）payload 与旧算法完全一致。

- [ ] **Step 4: 跑测试**

Run: `cd git-ferry-core && go test ./model -run 'TestComputeEntryHash|TestEnsureSchema' -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l model/ && git diff --stat`

### Task 9: core 装配（Service.Auth + Janitor）

**Files:**
- Modify: `git-ferry-core/service/bootstrap.go`, `service/service.go`
- Test: `git-ferry-core/service/service_auth_test.go`

**Interfaces:**
- Produces: `Service.Auth() *AuthService`；`NewService` 内装配并启动 janitor。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yi-nology/git-ferry-core/model"
)

func TestNewAuthServiceRepositoriesShareDB(t *testing.T) {
	svc, db := newAuthTestService(t)
	require.NotNil(t, svc)
	require.NotNil(t, db)
}
```

> 该用例验证构造器可用；`Service.Auth()` 的接线由 `go build ./...` 与壳层测试覆盖（`NewService` 需要临时目录/配置，单独构造成本高）。

- [ ] **Step 2: 实现接线**

`service/bootstrap.go` 的 `appRepositories` 增：

```go
	user      *repository.UserRepository
	role      *repository.RoleBindingRepository
	session   *repository.AuthSessionRepository
	apiKey    *repository.APIKeyRepository
```

`initRepositories` 返回前增：

```go
		user:    repository.NewUserRepository(db),
		role:    repository.NewRoleBindingRepository(db),
		session: repository.NewAuthSessionRepository(db),
		apiKey:  repository.NewAPIKeyRepository(db),
```

`service/service.go` 的 `Service` 结构体增：

```go
	auth *AuthService
```

`NewService` 中 `opLogService := ...` 之后：

```go
	authService := NewAuthService(db)
```

构造 `svc := &Service{...}` 时加 `auth: authService,`。

`NewService` 末尾（svc 已构造、bgCtx 已存在）调用：

```go
	svc.startAuthJanitor(bgCtx)
```

在 `service/service.go` 或 `identity_service.go` 增访问器：

```go
// Auth 返回身份与会话服务。
func (s *Service) Auth() *AuthService { return s.auth }
```

- [ ] **Step 3: 编译与测试**

Run: `cd git-ferry-core && go test ./service -run TestNewAuthServiceRepositoriesShareDB -v && go build ./...`
Expected: PASS + build 成功

- [ ] **Step 4: 全量 core 测试**

Run: `cd git-ferry-core && go test ./...`
Expected: PASS（若有迁移条数断言失败，按 v16 更新）

- [ ] **Step 5: 检查差异**

Run: `cd git-ferry-core && gofmt -l . && git diff --stat`

### Task 10: core 发版物料

**Files:**
- Modify: `git-ferry-core/CHANGELOG.md`
- Modify: `git-ferry-core/README.md`（身份能力一行）

- [ ] **Step 1: 写 CHANGELOG**

在顶部追加：

```markdown
## v0.67.0 (2026-12-05)

### Added
- 身份与会话（企业化 E1）：`users` / `role_bindings` / `auth_sessions` / `api_keys`
  四张表与 `AuthService`（本地密码 Argon2id、全局角色绑定、服务端会话、
  API Key 生命周期、OIDC JIT、bootstrap 首管理员）。
- 审计真实身份：`operation_logs` 增加 `actor_user_id` / `actor_source` /
  `request_id`，哈希链采用条件扩展，旧行仍可验证。

### Compatibility
- 新增均为加法；旧壳不读写新表，可安全先升级 core。
- 环境变量 API Key / scoped key / 内网自定义鉴权不受影响。
```

- [ ] **Step 2: README 能力表**

在 Governance / Ops 能力表中加一行：

```markdown
| Identity | Local users + sessions + scoped API keys + OIDC JIT (E1; projects in E2) |
```

- [ ] **Step 3: 检查差异**

Run: `cd git-ferry-core && git diff --stat`

## Phase B — 壳层认证链路

### Task 11: Principal 与认证运行时配置

**Files:**
- Modify: `internal/pkg/authz/authz.go`
- Modify: `biz/handler/git_sync/identity.go`
- Create: `biz/handler/git_sync/auth_runtime.go`
- Test: `internal/pkg/authz/authz_test.go`, `biz/handler/git_sync/identity_principal_test.go`

**Interfaces:**
- Produces:
  - `authz.Principal{ UserID uint; Username, DisplayName string; Role Role; Source string; SessionID uint; MustChange bool }`
  - `authz.WithPrincipal(ctx, Principal) context.Context`；`authz.PrincipalFromContext(ctx) (Principal, bool)`
  - `authz.(Principal).Actor() string`；`.CanWrite() bool`；`.IsAdmin() bool`
  - `handler.SetPrincipal(c, authz.Principal)`；`handler.GetPrincipal(c) (authz.Principal, bool)`
  - `handler.PrincipalFromRequest(c) authz.Principal`（无 Principal 时用 `GetAuthUser/GetAuthRole` 合成 `Source=external`）
  - `handler.SetAuthRuntime(AuthRuntime)`；`handler.AuthRuntimeConfig() AuthRuntime`
  - `AuthRuntime{ SessionCookie, CSRFCookie string; IdleTTL, AbsoluteTTL time.Duration; CookieSecure string; MaxFailures, WindowMinutes, IPPerMinute, MinPasswordLen, MaxPasswordLen int }`

- [ ] **Step 1: 写失败测试**

```go
package authz

import (
	"context"
	"testing"
)

func TestPrincipalRoundTrip(t *testing.T) {
	p := Principal{UserID: 7, Username: "alice", DisplayName: "Alice", Role: RoleOperator, Source: "session", SessionID: 9, MustChange: true}
	got, ok := PrincipalFromContext(WithPrincipal(context.Background(), p))
	if !ok || got != p {
		t.Fatalf("round trip mismatch: %#v %v", got, ok)
	}
	if p.Actor() != "Alice@alice" {
		t.Fatalf("actor: %s", p.Actor())
	}
	if !p.CanWrite() || p.IsAdmin() {
		t.Fatal("operator must write but not admin")
	}
}
```

- [ ] **Step 2: 实现 `authz.Principal`**

追加到 `internal/pkg/authz/authz.go`：

```go
// Principal 一次请求的已认证主体。
type Principal struct {
	UserID      uint
	Username    string
	DisplayName string
	Role        Role
	Source      string // session|oidc|api_key|env_key|external
	SessionID   uint
	MustChange  bool
}

func (p Principal) Actor() string {
	if p.DisplayName != "" && p.Username != "" {
		return p.DisplayName + "@" + p.Username
	}
	if p.Username != "" {
		return p.Username
	}
	return ""
}

func (p Principal) CanWrite() bool { return p.Role == RoleAdmin || p.Role == RoleOperator }
func (p Principal) IsAdmin() bool  { return p.Role == RoleAdmin }

var principalKey = ctxscope.NewKey[Principal]("git-ferry/authz.Principal")

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	if ctx == nil {
		return nil
	}
	return ctxscope.With(ctx, principalKey, p)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	return ctxscope.From(ctx, principalKey)
}
```

- [ ] **Step 3: 实现 handler 侧存取与运行时配置**

`biz/handler/git_sync/identity.go` 追加：

```go
const authPrincipalKey = "auth_principal"

func SetPrincipal(c appRequestContext, p authz.Principal) {
	if c == nil {
		return
	}
	c.Set(authPrincipalKey, p)
}

func GetPrincipal(c appRequestContext) (authz.Principal, bool) {
	if c == nil {
		return authz.Principal{}, false
	}
	p, ok := c.Value(authPrincipalKey).(authz.Principal)
	return p, ok
}

// PrincipalFromRequest 兼容内网自定义 Provider：没有显式 Principal 时
// 用 SetAuthUser/SetAuthRole 写入的值合成 external 主体。
func PrincipalFromRequest(c *app.RequestContext) authz.Principal {
	if p, ok := GetPrincipal(c); ok {
		return p
	}
	return authz.Principal{Username: GetAuthUser(c), Role: GetAuthRole(c), Source: "external"}
}
```

`biz/handler/git_sync/auth_runtime.go`：

```go
package git_sync

import "time"

// AuthRuntime 壳层认证运行时配置（main 启动时注入）。
type AuthRuntime struct {
	SessionCookie  string
	CSRFCookie     string
	IdleTTL        time.Duration
	AbsoluteTTL    time.Duration
	CookieSecure   string // auto|true|false
	MaxFailures    int
	WindowMinutes  int
	IPPerMinute    int
	MinPasswordLen int
	MaxPasswordLen int
}

var authRuntime = AuthRuntime{
	SessionCookie: "gf_session", CSRFCookie: "gf_csrf",
	IdleTTL: 8 * time.Hour, AbsoluteTTL: 168 * time.Hour, CookieSecure: "auto",
	MaxFailures: 5, WindowMinutes: 15, IPPerMinute: 30,
	MinPasswordLen: 12, MaxPasswordLen: 128,
}

func SetAuthRuntime(cfg AuthRuntime) {
	if cfg.SessionCookie != "" { authRuntime.SessionCookie = cfg.SessionCookie }
	if cfg.CSRFCookie != "" { authRuntime.CSRFCookie = cfg.CSRFCookie }
	if cfg.IdleTTL > 0 { authRuntime.IdleTTL = cfg.IdleTTL }
	if cfg.AbsoluteTTL > 0 { authRuntime.AbsoluteTTL = cfg.AbsoluteTTL }
	if cfg.CookieSecure != "" { authRuntime.CookieSecure = cfg.CookieSecure }
	if cfg.MaxFailures > 0 { authRuntime.MaxFailures = cfg.MaxFailures }
	if cfg.WindowMinutes > 0 { authRuntime.WindowMinutes = cfg.WindowMinutes }
	if cfg.IPPerMinute > 0 { authRuntime.IPPerMinute = cfg.IPPerMinute }
	if cfg.MinPasswordLen > 0 { authRuntime.MinPasswordLen = cfg.MinPasswordLen }
	if cfg.MaxPasswordLen > 0 { authRuntime.MaxPasswordLen = cfg.MaxPasswordLen }
}

func AuthRuntimeConfig() AuthRuntime { return authRuntime }
```

- [ ] **Step 4: 跑测试**

Run: `go test ./internal/pkg/authz ./biz/handler/git_sync -run 'TestPrincipal|TestIdentity' -v`
Expected: PASS

### Task 12: 组合鉴权链、CSRF、强制改密、登录限流

**Files:**
- Modify: `biz/router/git_sync/auth_hook.go`, `biz/handler/git_sync/oidc_auth.go`
- Create: `biz/handler/git_sync/auth_middleware.go`, `biz/handler/git_sync/login_limiter.go`
- Test: `biz/handler/git_sync/auth_middleware_test.go`, `biz/handler/git_sync/login_limiter_test.go`, `biz/router/git_sync/auth_chain_test.go`

**Interfaces:**
- Produces:
  - `handler.AuthenticateSession(ctx, *app.RequestContext) (authz.Principal, bool)`
  - `handler.AuthenticateOIDC(ctx, *app.RequestContext) (authz.Principal, bool)`
  - `handler.AuthenticateAPIKey(ctx, *app.RequestContext) (authz.Principal, bool)`
  - `handler.EnforceCSRF(*app.RequestContext) bool`（失败已写 403/审计）
  - `handler.BlockMustChange(*app.RequestContext, authz.Principal) bool`
  - `handler.LoginAllowed(username, ip string) bool`；`LoginFailed`；`LoginSucceeded`
  - `routergitsync.ResolveAuthMiddleware()` 返回组合链；Provider 仍优先独占。

- [ ] **Step 1: 写失败测试**（CSRF 与限流是纯函数，先测它们）

`auth_middleware_test.go`（handler 包）：

```go
package git_sync

import (
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/stretchr/testify/require"
)

func TestEnforceCSRF(t *testing.T) {
	SetAuthRuntime(AuthRuntime{CSRFCookie: "gf_csrf"})
	c := &app.RequestContext{}
	c.Request.Header.SetMethod(consts.MethodPost)
	c.Request.Header.SetCookie("gf_csrf", "abc")
	c.Request.Header.Set("X-CSRF-Token", "abc")
	require.True(t, EnforceCSRF(c))

	c2 := &app.RequestContext{}
	c2.Request.Header.SetMethod(consts.MethodPost)
	c2.Request.Header.SetCookie("gf_csrf", "abc")
	c2.Request.Header.Set("X-CSRF-Token", "nope")
	require.False(t, EnforceCSRF(c2))

	c3 := &app.RequestContext{}
	c3.Request.Header.SetMethod(consts.MethodGet)
	require.True(t, EnforceCSRF(c3))
}
```

`login_limiter_test.go`（handler 包）：

```go
package git_sync

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoginLimiterBackoff(t *testing.T) {
	ResetLoginLimiter()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	SetLoginLimiterNow(func() time.Time { return now })
	t.Cleanup(ResetLoginLimiter)

	for i := 0; i < 5; i++ {
		require.True(t, LoginAllowed("alice", "1.2.3.4"))
		LoginFailed("alice", "1.2.3.4")
	}
	require.False(t, LoginAllowed("alice", "1.2.3.4"))
	now = now.Add(2 * time.Second)
	require.False(t, LoginAllowed("alice", "1.2.3.4"), "backoff not elapsed")
	now = now.Add(4 * time.Second)
	require.True(t, LoginAllowed("alice", "1.2.3.4"), "backoff elapsed")
}
```

- [ ] **Step 2: 实现 CSRF 与限流**

实现放在 handler 包 `auth_middleware.go`（router 只调用，不复制一套）：

```go
// biz/handler/git_sync/auth_middleware.go
func EnforceCSRF(c *app.RequestContext) bool {
	switch string(c.Method()) {
	case "GET", "HEAD", "OPTIONS":
		return true
	}
	cookie := string(c.Cookie(authRuntime.CSRFCookie))
	header := string(c.GetHeader("X-CSRF-Token"))
	if cookie != "" && header != "" && subtle.ConstantTimeCompare([]byte(cookie), []byte(header)) == 1 {
		return true
	}
	RecordSecurityEvent(c, "auth.csrf_denied", "auth", "csrf", "missing or mismatched token")
	response.Biz(c, response.NewBizError(403, "csrf token invalid"))
	c.Abort()
	return false
}
```

`biz/handler/git_sync/login_limiter.go`：

```go
package git_sync

import (
	"sync"
	"time"
)

type loginBucket struct {
	failures     int
	blockedUntil time.Time
	last         time.Time
}

type ipWindow struct {
	count int
	start time.Time
}

var (
	loginLimiterMu   sync.Mutex
	loginLimiterNow  = time.Now
	loginBuckets     = map[string]*loginBucket{}
	loginIPWindows   = map[string]*ipWindow{}
)

func ResetLoginLimiter() {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	loginBuckets = map[string]*loginBucket{}
	loginIPWindows = map[string]*ipWindow{}
}

func SetLoginLimiterNow(fn func() time.Time) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	loginLimiterNow = fn
}

func loginBucketKey(username, ip string) string { return username + "|" + ip }

func LoginAllowed(username, ip string) bool {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	now := loginLimiterNow()
	// IP 窗口 30 次/分钟。
	w := loginIPWindows[ip]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &ipWindow{start: now}
		loginIPWindows[ip] = w
	}
	if w.count >= authRuntime.IPPerMinute {
		return false
	}
	b := loginBuckets[loginBucketKey(username, ip)]
	if b != nil && now.Before(b.blockedUntil) {
		return false
	}
	return true
}

func LoginFailed(username, ip string) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	now := loginLimiterNow()
	if w := loginIPWindows[ip]; w != nil {
		w.count++
	}
	key := loginBucketKey(username, ip)
	b := loginBuckets[key]
	if b == nil || now.Sub(b.last) > time.Duration(authRuntime.WindowMinutes)*time.Minute {
		b = &loginBucket{}
		loginBuckets[key] = b
	}
	b.failures++
	b.last = now
	if b.failures >= authRuntime.MaxFailures {
		backoff := time.Duration(1<<uint(b.failures-authRuntime.MaxFailures)) * time.Second
		if backoff > time.Minute {
			backoff = time.Minute
		}
		b.blockedUntil = now.Add(backoff)
	}
}

func LoginSucceeded(username, ip string) {
	loginLimiterMu.Lock()
	defer loginLimiterMu.Unlock()
	delete(loginBuckets, loginBucketKey(username, ip))
}
```

- [ ] **Step 3: 实现三个 Authenticator 与组合链**

`biz/handler/git_sync/auth_middleware.go`：

```go
package git_sync

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oagentkit/guardx/logredact"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

func keyFingerprint(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])[:8]
}

func AuthenticateSession(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	token := string(c.Cookie(authRuntime.SessionCookie))
	if token == "" {
		return authz.Principal{}, false
	}
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, role, sess, err := svc.Auth().ValidateSession(ctx, token, authRuntime.IdleTTL, authRuntime.AbsoluteTTL)
	if err != nil {
		return authz.Principal{}, false
	}
	return authz.Principal{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
		Role: ParseRole(role), Source: "session", SessionID: sess.ID,
		MustChange: u.MustChangePassword,
	}, true
}

func AuthenticateAPIKey(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	key := string(c.GetHeader("X-API-Key"))
	if key == "" {
		return authz.Principal{}, false
	}
	if role, ok := ResolveAPIKeyRole(key); ok {
		// 主共享 Key：映射到 bootstrap 管理员；scoped key：无用户行。
		if GetAPIKey() != "" && subtle.ConstantTimeCompare([]byte(key), []byte(GetAPIKey())) == 1 {
			svc := GetSyncService()
			if svc == nil {
				return authz.Principal{}, false
			}
			u, err := svc.Auth().FindBootstrapAdmin(ctx)
			if err != nil {
				return authz.Principal{}, false
			}
			return authz.Principal{UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: ParseRole(string(role)), Source: "env_key"}, true
		}
		return authz.Principal{Username: "api-key:" + keyFingerprint(key), Role: role, Source: "api_key"}, true
	}
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, role, _, err := svc.Auth().VerifyAPIKey(ctx, key)
	if err != nil {
		return authz.Principal{}, false
	}
	return authz.Principal{UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: ParseRole(role), Source: "api_key"}, true
}

func AuthenticateOIDC(ctx context.Context, c *app.RequestContext) (authz.Principal, bool) {
	claims, cfg, ok := resolveOIDCClaims(c)
	if !ok {
		return authz.Principal{}, false
	}
	userClaim := cfg.UserClaim
	if userClaim == "" {
		userClaim = "sub"
	}
	roleClaim := cfg.RoleClaim
	if roleClaim == "" {
		roleClaim = "role"
	}
	username := stringClaim(claims.Extra, userClaim)
	if username == "" {
		username = claims.Sub
	}
	role := stringClaim(claims.Extra, roleClaim)
	if role == "" {
		role = cfg.DefaultRole
	}
	email := stringClaim(claims.Extra, "email")
	svc := GetSyncService()
	if svc == nil {
		return authz.Principal{}, false
	}
	u, err := svc.Auth().EnsureExternalUser(ctx, "oidc", cfg.Issuer, claims.Sub, username, email, role)
	if err != nil {
		return authz.Principal{}, false
	}
	if u.Status != model.UserStatusActive {
		return authz.Principal{}, false
	}
	effective, err := svc.Auth().EffectiveRole(ctx, u.ID)
	if err != nil {
		return authz.Principal{}, false
	}
	return authz.Principal{UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: ParseRole(effective), Source: "oidc"}, true
}

// BlockMustChange 强制改密：会话来源只放行四个自查端点。
func BlockMustChange(c *app.RequestContext, p authz.Principal) bool {
	if !p.MustChange || p.Source != "session" {
		return false
	}
	path := string(c.Path())
	method := string(c.Method())
	allowed := path == "/api/v1/auth/me" ||
		path == "/api/v1/auth/password" ||
		path == "/api/v1/auth/logout" ||
		(path == "/api/v1/auth/sessions" && method == "GET")
	if allowed {
		return false
	}
	response.Biz(c, response.NewBizError(403, "password_change_required"))
	c.Abort()
	return true
}

// RecordSecurityEvent 记录安全事件（CSRF/限流等中间件层），失败不阻塞主流程。
func RecordSecurityEvent(c *app.RequestContext, action, resourceType, resourceKey, detail string) {
	p := PrincipalFromRequest(c)
	entry := &corebridge.OperationLog{
		Action: action, ResourceType: resourceType, ResourceKey: resourceKey, Resource: action,
		Actor: p.Actor(), ActorUserID: p.UserID, ActorSource: p.Source,
		IP: c.ClientIP(), Status: "failed", Detail: logredact.Redact(detail),
		RequestID: string(c.Response.Header.Get("X-Request-ID")),
	}
	if svc := GetSyncService(); svc != nil {
		_ = svc.RecordOperation(context.Background(), entry)
	}
}

// RecordLoginAudit 登录成功/失败审计（此时还没有 Principal）。
func RecordLoginAudit(c *app.RequestContext, username string, userID uint, status, detail string) {
	entry := &corebridge.OperationLog{
		Action: "auth.login", ResourceType: "user", ResourceKey: username,
		Resource: "登录 " + username, Actor: username, ActorUserID: userID,
		ActorSource: "local", IP: c.ClientIP(), Status: status,
		Detail: logredact.Redact(detail), RequestID: string(c.Response.Header.Get("X-Request-ID")),
	}
	if svc := GetSyncService(); svc != nil {
		_ = svc.RecordOperation(context.Background(), entry)
	}
}
```

`biz/router/git_sync/auth_hook.go` 替换 `ResolveAuthMiddleware`：

```go
func ResolveAuthMiddleware() app.HandlerFunc {
	if authProvider != nil {
		if mw := authProvider(); mw != nil {
			return mw
		}
	}
	return func(ctx context.Context, c *app.RequestContext) {
		p, ok := handler.AuthenticateSession(ctx, c)
		fromSession := ok
		if !ok {
			if p, ok = handler.AuthenticateOIDC(ctx, c); !ok {
				p, ok = handler.AuthenticateAPIKey(ctx, c)
			}
		}
		if !ok {
			c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			c.Abort()
			return
		}
		if fromSession {
			if !handler.EnforceCSRF(c) {
				return
			}
			if handler.BlockMustChange(c, p) {
				return
			}
		}
		handler.SetPrincipal(c, p)
		handler.SetAuthUser(c, p.Actor())
		handler.SetAuthRole(c, p.Role)
		c.Next(authz.WithPrincipal(ctx, p))
	}
}
```

`resolveOIDCClaims`：把现有 `OIDCAuthMiddleware` 的校验抽成无副作用函数：

```go
func resolveOIDCClaims(c *app.RequestContext) (*jwtClaims, *OIDCConfig, bool) {
	if oidcCfg == nil || !oidcCfg.Enabled || (oidcCfg.Secret == "" && len(oidcCfg.Keys) == 0) {
		return nil, nil, false
	}
	cfg := *oidcCfg
	authzHeader := string(c.GetHeader("Authorization"))
	if !strings.HasPrefix(authzHeader, "Bearer ") {
		return nil, nil, false
	}
	token := strings.TrimSpace(strings.TrimPrefix(authzHeader, "Bearer "))
	claims, err := parseHS256JWT(token, cfg.Secret, cfg.Keys)
	if err != nil {
		return nil, nil, false
	}
	if cfg.Issuer != "" && claims.Iss != cfg.Issuer {
		return nil, nil, false
	}
	if cfg.Audience != "" && !audienceHas(claims.Aud, cfg.Audience) {
		return nil, nil, false
	}
	return claims, &cfg, true
}
```

`OIDCAuthMiddleware` 改为：调 `AuthenticateOIDC`，成功写 Principal 并 `c.Next`，失败 401（保持旧函数可用于内网/测试）。

- [ ] **Step 4: 跑测试**

Run: `go test ./biz/handler/git_sync ./biz/router/git_sync -run 'TestEnforceCSRF|TestLoginLimiter|TestAuth' -v`
Expected: PASS

- [ ] **Step 5: 检查差异**

Run: `gofmt -l biz/ internal/ && git diff --stat`

### Task 13: 登录/登出/me/改密/会话 HTTP

**Files:**
- Create: `biz/handler/git_sync/auth.go`
- Test: `biz/handler/git_sync/auth_test.go`

**Interfaces:**
- Produces:
  - `Login`、`Logout`、`Me`、`ChangePassword`、`ListMySessions`、`RevokeMySession`
  - Cookie helpers `setSessionCookies` / `clearSessionCookies`
  - `RecordLoginAudit(c, username string, userID uint, status, detail string)`
  - DTO：`authMeDTO`（id/username/display_name/role/source/must_change_password/capabilities）

- [ ] **Step 1: 写失败测试**（`TestMain` 已提供真实 core service，见 `webhook_receive_test.go`）

```go
func TestLoginRejectsWrongPassword(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	username := fmt.Sprintf("login-test-%d", time.Now().UnixNano())
	_, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: username, Password: "login-password-1", Role: "readonly",
	})
	require.NoError(t, err)

	h := server.New()
	h.POST("/api/v1/auth/login", Login)
	body := fmt.Sprintf(`{"username":%q,"password":"wrong-password"}`, username)
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/login",
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.NotContains(t, w.Body.String(), "not found", "不得泄漏用户是否存在")
}

func TestLoginSuccessSetsCookies(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	username := fmt.Sprintf("login-ok-%d", time.Now().UnixNano())
	_, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: username, Password: "login-password-1", Role: "readonly",
	})
	require.NoError(t, err)

	h := server.New()
	h.POST("/api/v1/auth/login", Login)
	body := fmt.Sprintf(`{"username":%q,"password":"login-password-1"}`, username)
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/login",
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Equal(t, http.StatusOK, w.Code)
	allCookies := ""
	for _, v := range w.Header().PeekAll("Set-Cookie") {
		allCookies += string(v)
	}
	require.Contains(t, allCookies, "gf_session=")
	require.Contains(t, allCookies, "gf_csrf=")
	require.Contains(t, w.Body.String(), `"role":"readonly"`)
}
```

> 需要 `corebridge.CreateUserInput` 类型别名（Task 17 统一补；本任务先加）。

- [ ] **Step 2: 实现 `auth.go`**

关键点（完整代码按此写）：

```go
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func Login(ctx context.Context, c *app.RequestContext) {
	var req loginRequest
	if err := c.BindJSON(&req); err != nil || req.Username == "" || req.Password == "" {
		response.Biz(c, response.NewBizError(400, "username and password are required"))
		return
	}
	ip := c.ClientIP()
	if !LoginAllowed(req.Username, ip) {
		RecordLoginAudit(c, req.Username, 0, "failed", "rate_limited")
		response.Biz(c, response.NewBizError(429, "too many attempts, try later"))
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.Biz(c, response.NewBizError(503, "service unavailable"))
		return
	}
	u, err := svc.Auth().Authenticate(ctx, req.Username, req.Password)
	if err != nil {
		LoginFailed(req.Username, ip)
		RecordLoginAudit(c, req.Username, 0, "failed", "invalid_credentials")
		response.Biz(c, response.NewBizError(401, "invalid credentials"))
		return
	}
	LoginSucceeded(req.Username, ip)
	token, sess, err := svc.Auth().CreateSession(ctx, u.ID, ip, string(c.GetHeader("User-Agent")), authRuntime.IdleTTL, authRuntime.AbsoluteTTL)
	if err != nil {
		response.Biz(c, response.NewBizError(500, "create session failed"))
		return
	}
	csrf, err := newCSRFToken()
	if err != nil {
		response.Biz(c, response.NewBizError(500, "create csrf token failed"))
		return
	}
	setSessionCookies(c, token, csrf, sess.ExpiresAt)
	role, _ := svc.Auth().EffectiveRole(ctx, u.ID)
	RecordLoginAudit(c, u.Username, u.ID, "success", "")
	response.Success(c, authMeDTOFromUser(u, role, "session"))
}
```

`setSessionCookies`：

```go
func setSessionCookies(c *app.RequestContext, token, csrf string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	secure := cookieSecure(c)
	c.SetCookie(authRuntime.SessionCookie, token, maxAge, "/", "", protocol.CookieSameSiteLaxMode, secure, true)
	c.SetCookie(authRuntime.CSRFCookie, csrf, maxAge, "/", "", protocol.CookieSameSiteLaxMode, secure, false)
}

func cookieSecure(c *app.RequestContext) bool {
	switch authRuntime.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	default:
		if c.Request.IsTLS() { return true }
		return strings.EqualFold(string(c.GetHeader("X-Forwarded-Proto")), "https")
	}
}
```

`Me`：

```go
func Me(ctx context.Context, c *app.RequestContext) {
	p := PrincipalFromRequest(c)
	if p.Username == "" && p.UserID == 0 {
		response.Biz(c, response.NewBizError(401, "unauthorized"))
		return
	}
	response.Success(c, principalDTO(p))
}
```

`Logout`：若 `p.Source=="session"`，`svc.Auth().RevokeSession(ctx,p.SessionID,p.UserID,false)`；清 Cookie；审计。

`ChangePassword`：bind `current_password/new_password`；`svc.Auth().ChangePassword`；成功后 `RevokeUserSessions(ctx,p.UserID,p.SessionID)`；审计；返回 204。

`ListMySessions`：`svc.Auth().ListSessions`；DTO 排除 token_hash；`current` = id==p.SessionID。

`RevokeMySession`：解析 `c.Param("id")`；`svc.Auth().RevokeSession(id,p.UserID,false)`；审计。

- [ ] **Step 3: 跑测试**

Run: `go test ./biz/handler/git_sync -run 'TestLogin|TestMe|TestLogout|TestChangePassword' -v`
Expected: PASS

### Task 14: 用户管理 HTTP（admin）

**Files:**
- Create: `biz/handler/git_sync/users.go`
- Test: `biz/handler/git_sync/users_test.go`

**Interfaces:**
- Produces: `ListUsers`、`CreateUser`、`UpdateUser`、`SetUserRole`、`SetUserStatus`、`ResetUserPassword`、`ListUserSessions`、`RevokeUserSessions`。
- 所有入口先 `requireAdminRole(c)`。

- [ ] **Step 1: 写失败测试**

```go
func TestCreateUserRequiresAdmin(t *testing.T) {
	// readonly 角色 → 403；admin → 201/200 且响应不含 password_hash。
}
```

- [ ] **Step 2: 实现**

- `CreateUser`：bind `{username,display_name,email,password,role,must_change_password}`；`svc.Auth().CreateUser`；映射错误：`ErrUserExists`→409，`ErrPasswordPolicy/ErrInvalidUsername`→400；审计 `user.create`；返回用户 DTO（不含哈希）。
- `ListUsers`：query `offset/limit/search/status`；默认 50；返回 `{list,total}`。
- `UpdateUser`：bind `{display_name,email}` 指针。
- `SetUserRole`：bind `{role}`；`SetUserRole`；`ErrLastAdmin`→409；审计 `user.role`（detail 记录 old→new）。
- `SetUserStatus`：bind `{status}`；`SetUserStatus`；`ErrLastAdmin`→409；禁止把自己禁用（`p.UserID==id && status==disabled` → 400）；审计 `user.status`。
- `ResetUserPassword`：bind `{password?}`；`ResetPassword`；若返回明文，响应 `{password: "..."}`（只此一次）；审计 `auth.password.reset`（detail 不含明文）。
- `ListUserSessions` / `RevokeUserSessions`：管理员视角；后者 `RevokeUserSessions(ctx,id,0)`；审计 `auth.session.revoke`。

- [ ] **Step 3: 跑测试**

Run: `go test ./biz/handler/git_sync -run 'TestCreateUser|TestSetUser|TestResetPassword' -v`
Expected: PASS

### Task 15: API Key HTTP（自助 + 管理员）

**Files:**
- Create: `biz/handler/git_sync/apikey_http.go`
- Test: `biz/handler/git_sync/apikey_http_test.go`

**Interfaces:**
- Produces:
  - `ListMyAPIKeys`、`CreateMyAPIKey`、`RevokeMyAPIKey`
  - `AdminListAPIKeys`、`AdminCreateAPIKey`、`AdminRevokeAPIKey`
  - DTO 不含 `key_hash`；创建响应 `{key, plaintext}` 明文只出现一次。

- [ ] **Step 1: 写失败测试**

```go
func TestCreateMyAPIKeyReturnsPlaintextOnce(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	username := fmt.Sprintf("key-test-%d", time.Now().UnixNano())
	u, err := svc.Auth().CreateUser(context.Background(), corebridge.CreateUserInput{
		Username: username, Password: "key-password-1", Role: "operator",
	})
	require.NoError(t, err)

	h := server.New()
	h.Use(func(ctx context.Context, c *app.RequestContext) {
		SetPrincipal(c, authz.Principal{UserID: u.ID, Username: u.Username, Role: RoleOperator, Source: "session"})
		c.Next(ctx)
	})
	h.POST("/api/v1/auth/keys", CreateMyAPIKey)
	h.GET("/api/v1/auth/keys", ListMyAPIKeys)

	body := `{"name":"ci"}`
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/keys",
		&ut.Body{Body: strings.NewReader(body), Len: len(body)},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"plaintext":"gf_`)

	w2 := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/auth/keys", nil)
	require.Equal(t, http.StatusOK, w2.Code)
	require.NotContains(t, w2.Body.String(), "plaintext")
	require.NotContains(t, w2.Body.String(), "key_hash")
}
```

- [ ] **Step 2: 实现**

- 自助接口：Principal 必须 `UserID > 0`（external/进程内 scoped key 没有用户行 → 403 `local account required`）。
- `CreateMyAPIKey`：bind `{name, role?, expires_at?}`；`expires_at` 用 RFC3339；`svc.Auth().CreateAPIKey(ctx, p.UserID, ...)`；审计 `api_key.create`（detail 只含 key id/name，不含明文）。
- `ListMyAPIKeys` / `RevokeMyAPIKey`：按 `p.UserID` 过滤；吊销时 `admin=false`。
- 管理员接口：入口 `requireAdminRole(c)`；可指定 `user_id`；`RevokeAPIKey(..., admin=true)`；审计同上。
- `apiKeyDTO(k)`：`{id,name,prefix,user_id,role,expires_at,last_used_at,revoked_at,created_at}`。

- [ ] **Step 3: 跑测试**

Run: `go test ./biz/handler/git_sync -run 'TestCreateMyAPIKey|TestAdminAPIKey' -v`
Expected: PASS

### Task 16: 审计真实身份、登录审计与 OIDC JIT 收口

**Files:**
- Modify: `biz/handler/git_sync/audit.go`, `biz/handler/git_sync/oidc_auth.go`
- Test: `biz/handler/git_sync/audit_identity_test.go`, `biz/handler/git_sync/oidc_jit_test.go`

**Interfaces:**
- Produces:
  - `RecordSecurityEvent(c, action, resourceType, resourceKey, detail string)`
  - `RecordLoginAudit(c, username string, userID uint, status, detail string)`
  - `recordAuditDetail` 写 `ActorUserID/ActorSource/RequestID`。

- [ ] **Step 1: 写失败测试**

```go
func TestRecordAuditUsesPrincipal(t *testing.T) {
	svc := GetSyncService()
	require.NotNil(t, svc)
	c := &app.RequestContext{}
	c.Request.Header.SetMethod("POST")
	c.Response.Header.Set("X-Request-ID", "req-1")
	SetPrincipal(c, authz.Principal{
		UserID: 42, Username: "alice", DisplayName: "Alice", Role: RoleOperator, Source: "session",
	})
	RecordSecurityEvent(c, "auth.csrf_denied", "auth", "csrf", "test")

	logs, _, err := svc.ListOperations(context.Background(), 0, 1, nil)
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	e := logs[0]
	require.Equal(t, uint(42), e.ActorUserID)
	require.Equal(t, "session", e.ActorSource)
	require.Equal(t, "req-1", e.RequestID)
	require.Contains(t, e.Actor, "@alice")
}
```

- [ ] **Step 2: 实现**

`audit.go` 的 `recordAuditDetail`：

```go
p := PrincipalFromRequest(c)
actor := p.Actor()
if actor == "" {
	// 兼容旧脚本/内网 Provider 未写身份的情况
	actor = string(c.GetHeader("X-User"))
}
if actor == "" {
	actor = "anonymous"
}
entry := &corebridge.OperationLog{
	Action: action, ResourceType: resourceType, ResourceKey: resourceKey,
	Resource: resource, Actor: actor, IP: c.ClientIP(),
	Status: corebridge.StatusSuccess, Detail: logredact.Redact(detail),
	ActorUserID: p.UserID, ActorSource: p.Source,
	RequestID: string(c.Response.Header.Get("X-Request-ID")),
}
```

`RecordSecurityEvent` 是 `recordAuditDetail` 的导出包一层（固定 `status` 可传 failed）；`RecordLoginAudit` 在登录时还没有 Principal，直接构造 `corebridge.OperationLog{Actor: username, ActorSource: "local", Status: status, Detail: detail}`，`ActorUserID` 用入参。

`oidc_auth.go`：保留 `OIDCAuthMiddleware`，内部改为 `AuthenticateOIDC`（Task 12 已实现），确保：
- JIT 首次建用户用 `role_claim`；
- 第二次登录复用；
- disabled 用户拒绝（`AuthenticateOIDC` 已检查 `u.Status`）。

- [ ] **Step 3: 跑测试**

Run: `go test ./biz/handler/git_sync -run 'TestRecordAudit|TestOIDCJIT' -v`
Expected: PASS

### Task 17: corebridge 类型透出、路由、配置与启动 Bootstrap

**Files:**
- Modify: `internal/corebridge/corebridge.go`, `internal/corebridge/shellconfig.go`, `biz/router/custom.go`, `main.go`
- Test: `internal/corebridge/shellconfig_test.go`, `biz/router/git_sync/auth_chain_test.go`

**Interfaces:**
- Produces:
  - corebridge 别名：`User`、`RoleBinding`、`AuthSession`、`APIKey`、`CreateUserInput`、`UpdateUserInput`、`UserFilter`、`AuthService`、`GeneratePassword`。
  - `ShellConfig.Auth *AuthSettings`；`AuthSettings` 字段与 yaml 对应。
  - 路由：`/api/v1/auth/login`（公共）、`/api/v1/auth/*`、`/api/v1/users/*`、`/api/v1/api-keys/*`。
  - `main.go` 启动时 `SetAuthRuntime` + bootstrap。

- [ ] **Step 1: corebridge 别名**

```go
type (
	User           = model.User
	RoleBinding    = model.RoleBinding
	AuthSession    = model.AuthSession
	APIKey         = model.APIKey
	AuthService    = coreservice.AuthService
	CreateUserInput = coreservice.CreateUserInput
	UpdateUserInput = coreservice.UpdateUserInput
	UserFilter      = repository.UserFilter
)

func GeneratePassword() (string, error) { return coreservice.GeneratePassword() }
```

- [ ] **Step 2: 配置**

`shellconfig.go`：

```go
type AuthSessionSettings struct {
	CookieName        string `yaml:"cookie_name"`
	CSRFCookieName    string `yaml:"csrf_cookie_name"`
	IdleTTLMinutes    int    `yaml:"idle_ttl_minutes"`
	AbsoluteTTLHours  int    `yaml:"absolute_ttl_hours"`
	CookieSecure      string `yaml:"cookie_secure"`
}
type AuthLoginSettings struct {
	MaxFailures  int `yaml:"max_failures"`
	WindowMinutes int `yaml:"window_minutes"`
	IPPerMinute  int `yaml:"ip_per_minute"`
}
type AuthPasswordSettings struct {
	MinLength int `yaml:"min_length"`
	MaxLength int `yaml:"max_length"`
}
type AuthBootstrapSettings struct {
	AdminUsername string `yaml:"admin_username"`
	PasswordEnv   string `yaml:"password_env"`
}
type AuthSettings struct {
	Session   AuthSessionSettings   `yaml:"session"`
	Login     AuthLoginSettings     `yaml:"login"`
	Password  AuthPasswordSettings  `yaml:"password"`
	Bootstrap AuthBootstrapSettings `yaml:"bootstrap"`
	OIDC      *OIDCSettings         `yaml:"oidc"`
}
```

`shellOverlay.Auth` 改为 `Auth *AuthSettings`；`LoadShellConfig` 的 `OIDC` 取 `overlay.Auth.OIDC`（为空时保持 nil），`Auth` 取 `overlay.Auth`。

- [ ] **Step 3: 路由**

`biz/router/custom.go` 追加：

```go
	// 登录公开入口：不走 _apiMw() 的 AuthMiddleware。
	r.POST("/api/v1/auth/login", requestid.New(), git_sync.Login)

	authAPI := r.Group("/api/v1/auth", requestid.New(), routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	authAPI.GET("/me", git_sync.Me)
	authAPI.POST("/logout", git_sync.Logout)
	authAPI.POST("/password", git_sync.ChangePassword)
	authAPI.GET("/sessions", git_sync.ListMySessions)
	authAPI.POST("/sessions/:id/revoke", git_sync.RevokeMySession)
	authAPI.GET("/keys", git_sync.ListMyAPIKeys)
	authAPI.POST("/keys", git_sync.CreateMyAPIKey)
	authAPI.POST("/keys/:id/revoke", git_sync.RevokeMyAPIKey)

	usersAPI := r.Group("/api/v1/users", requestid.New(), routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	usersAPI.GET("", git_sync.ListUsers)
	usersAPI.POST("", git_sync.CreateUser)
	usersAPI.PATCH("/:id", git_sync.UpdateUser)
	usersAPI.POST("/:id/role", git_sync.SetUserRole)
	usersAPI.POST("/:id/status", git_sync.SetUserStatus)
	usersAPI.POST("/:id/password/reset", git_sync.ResetUserPassword)
	usersAPI.GET("/:id/sessions", git_sync.ListUserSessions)
	usersAPI.POST("/:id/sessions/revoke-all", git_sync.RevokeUserSessions)

	keysAPI := r.Group("/api/v1/api-keys", requestid.New(), routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	keysAPI.GET("", git_sync.AdminListAPIKeys)
	keysAPI.POST("", git_sync.AdminCreateAPIKey)
	keysAPI.POST("/:id/revoke", git_sync.AdminRevokeAPIKey)
```

- [ ] **Step 4: main bootstrap**

`main.go` 在 `SetSyncServiceGetter` / `SetAPIKey` 之后：

```go
	authCfg := shellCfg.Auth
	if authCfg != nil {
		git_sync.SetAuthRuntime(git_sync.AuthRuntime{
			SessionCookie: authCfg.Session.CookieName,
			CSRFCookie:    authCfg.Session.CSRFCookieName,
			IdleTTL:       time.Duration(authCfg.Session.IdleTTLMinutes) * time.Minute,
			AbsoluteTTL:   time.Duration(authCfg.Session.AbsoluteTTLHours) * time.Hour,
			CookieSecure:  authCfg.Session.CookieSecure,
			MaxFailures:   authCfg.Login.MaxFailures,
			WindowMinutes: authCfg.Login.WindowMinutes,
			IPPerMinute:   authCfg.Login.IPPerMinute,
			MinPasswordLen: authCfg.Password.MinLength,
			MaxPasswordLen: authCfg.Password.MaxLength,
		})
	}

	// 首管理员：空库时创建；release 模式无 env 密码直接拒绝启动。
	if n, err := syncSvc.Auth().UserCount(context.Background()); err == nil && n == 0 {
		username := "admin"
		passwordEnv := "GIT_SYNC_BOOTSTRAP_ADMIN_PASSWORD"
		if authCfg != nil {
			if authCfg.Bootstrap.AdminUsername != "" { username = authCfg.Bootstrap.AdminUsername }
			if authCfg.Bootstrap.PasswordEnv != "" { passwordEnv = authCfg.Bootstrap.PasswordEnv }
		}
		pw := os.Getenv(passwordEnv)
		generated := false
		if pw == "" {
			if shellCfg.Server.Mode == "release" {
				proclog.ExitOnFail("首次启动需要 "+passwordEnv+"（release 模式不允许生成随机管理员密码）", nil)
			}
			var gerr error
			pw, gerr = corebridge.GeneratePassword()
			proclog.ExitOnFail("生成管理员密码失败", gerr)
			generated = true
		}
		if _, err := syncSvc.Auth().BootstrapAdmin(context.Background(), username, pw); err != nil {
			proclog.ExitOnFail("创建首管理员失败", err)
		}
		if generated {
			logx.Warn("bootstrap admin password generated — 登录后立即修改", "username", username, "password", pw)
		}
	}
```

> `proclog.ExitOnFail(msg string, err error)`；`os`/`time`/`context`/`logx` import 补齐。

- [ ] **Step 5: 配置解析测试**

`shellconfig_test.go` 写入临时 yaml：

```yaml
auth:
  session:
    idle_ttl_minutes: 60
    absolute_ttl_hours: 24
    cookie_secure: auto
  bootstrap:
    admin_username: root
    password_env: MY_ADMIN_PW
```

断言 `LoadShellConfig(path).Auth.Session.IdleTTLMinutes == 60`、`Bootstrap.AdminUsername == "root"`。

- [ ] **Step 6: 跑测试**

Run: `go test ./internal/corebridge ./biz/router/git_sync -run 'TestShellConfig|TestAuthChain' -v`
Expected: PASS

### Task 18: 前端登录态、HTTP 客户端与路由守卫

**Files:**
- Modify: `frontend/src/stores/auth.ts`, `frontend/src/api/http.ts`, `frontend/src/views/login/Login.vue`, `frontend/src/router/index.ts`
- Create: `frontend/src/api/auth.ts`, `frontend/src/composables/useAuth.ts`
- Test: `npm run build:check`

**Interfaces:**
- Produces:
  - `useAuthStore`: `mode('session'|'apikey')`, `user`, `role`, `mustChangePassword`, `ready`, `login(username,password)`, `loginWithKey(key)`, `logout()`, `fetchMe()`。
  - `api/auth.ts`: `login`, `logout`, `me`, `changePassword`, `listSessions`, `revokeSession`, `listKeys`, `createKey`, `revokeKey`。
  - Axios：`withCredentials: true`；会话模式带 `X-CSRF-Token`；401 清状态跳登录。

- [ ] **Step 1: 认证 store 双模式**

```ts
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { useLocalStorage } from '@vueuse/core'
import * as authApi from '@/api/auth'

interface AuthUser {
  id: number
  username: string
  display_name: string
  role: 'admin' | 'operator' | 'readonly'
  source: string
  must_change_password: boolean
}

export const useAuthStore = defineStore('auth', () => {
  const apiKey = useLocalStorage<string>('git-sync-api-key', '')
  const user = ref<AuthUser | null>(null)
  const mode = ref<'session' | 'apikey'>(apiKey.value ? 'apikey' : 'session')
  const ready = ref(false)

  const isAuthenticated = computed(() => !!user.value)
  const isAdmin = computed(() => user.value?.role === 'admin')
  const canWrite = computed(() => user.value?.role === 'admin' || user.value?.role === 'operator')
  const mustChangePassword = computed(() => !!user.value?.must_change_password)

  async function fetchMe() {
    try {
      const me = await authApi.me()
      user.value = me
      mode.value = me.source === 'api_key' || me.source === 'env_key' ? 'apikey' : 'session'
    } catch {
      user.value = null
    } finally {
      ready.value = true
    }
  }

  async function login(username: string, password: string) {
    const me = await authApi.login(username, password)
    user.value = me
    mode.value = 'session'
    ready.value = true
  }

  async function loginWithKey(key: string) {
    apiKey.value = key
    mode.value = 'apikey'
    await fetchMe()
    if (!user.value) throw new Error('API Key 无效')
  }

  async function logout() {
    try { if (mode.value === 'session') await authApi.logout() } catch { /* 本地仍清 */ }
    user.value = null
    if (mode.value === 'apikey') apiKey.value = ''
  }

  function getApiKey() {
    return apiKey.value
  }

  return { apiKey, user, mode, ready, isAuthenticated, isAdmin, canWrite, mustChangePassword, fetchMe, login, loginWithKey, logout, getApiKey }
})
```

- [ ] **Step 2: Axios**

```ts
const http = axios.create({
  baseURL: '/api/v1',
  timeout: 30000,
  withCredentials: true,
  headers: { 'Content-Type': 'application/json' },
})

function readCookie(name: string): string {
  const m = document.cookie.match(new RegExp('(?:^|; )' + name + '=([^;]*)'))
  return m ? decodeURIComponent(m[1]) : ''
}

http.interceptors.request.use((config) => {
  const authStore = useAuthStore()
  if (authStore.mode === 'apikey') {
    const key = authStore.getApiKey()
    if (key) config.headers['X-API-Key'] = key
  } else if ((config.method || 'get').toUpperCase() !== 'GET') {
    const csrf = readCookie('gf_csrf')
    if (csrf) config.headers['X-CSRF-Token'] = csrf
  }
  return config
})
```

401 handler：`authStore.user = null`，若不在 `/login` 跳转。

- [ ] **Step 3: 登录页双页签**

- Tabs: `账号登录`（默认）/ `API Key`。
- 账号表单：`username`、`password`，提交 `authStore.login`；成功后 `router.push(mustChange ? '/settings/password' : '/dashboard')`。
- API Key 表单：沿用现有输入，提交 `authStore.loginWithKey`；提示「兼容模式」。
- 错误用 `message.error(e.message)`。

- [ ] **Step 4: 路由守卫**

```ts
router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.ready) await auth.fetchMe()
  const requiresAuth = to.matched.some((r) => r.meta.requiresAuth)
  if (requiresAuth && !auth.isAuthenticated) return '/login'
  if (to.path === '/login' && auth.isAuthenticated) return '/dashboard'
  if (auth.mustChangePassword && to.path !== '/settings/password') return '/settings/password'
  if (to.meta.requiresAdmin && !auth.isAdmin) return '/dashboard'
  return true
})
```

新增路由：`/settings/users`（`requiresAdmin`）、`/settings/api-keys`、`/settings/sessions`、`/settings/password`。

- [ ] **Step 5: 构建**

Run: `cd frontend && npm run build:check`
Expected: PASS。`vue-tsc` 会抓出 `mode`/`getApiKey` 的类型不一致，按报错修正。

### Task 19: 前端用户/Key/会话/改密页面与用户菜单

**Files:**
- Create: `frontend/src/views/settings/Users.vue`, `frontend/src/views/settings/APIKeys.vue`, `frontend/src/views/settings/Sessions.vue`, `frontend/src/views/settings/Password.vue`
- Modify: `frontend/src/components/layout/AppLayout.vue`
- Test: `npm run build:check` + 手工走查

- [ ] **Step 1: `Users.vue`**

Ant Design Vue `a-table` + `a-modal`：
- 列：用户名、显示名、邮箱、角色、状态、最后登录、操作。
- 操作：编辑（显示名/邮箱）、改角色（下拉 admin/operator/readonly）、启用/禁用、重置密码（弹窗显示一次明文）。
- 新建用户弹窗：用户名/显示名/邮箱/初始密码/角色/强制改密。
- 角色修改/禁用后刷新列表；错误 `message.error`。

- [ ] **Step 2: `APIKeys.vue`**

- “我的 Key”：列表（名称/前缀/角色/过期/最后使用/状态），新建弹窗（名称/角色/过期天数），创建成功后用 `a-modal` 展示明文并提供复制按钮（关闭后不可再查看）。
- 管理员可见“全部 Key”：按用户过滤，可吊销。

- [ ] **Step 3: `Sessions.vue`**

- 列表：IP、User-Agent、创建时间、最后活跃、过期时间、当前标记；单条吊销；管理员可看指定用户会话（从用户页跳转）。

- [ ] **Step 4: `Password.vue`**

- 当前密码/新密码/确认新密码；成功后 `auth.fetchMe()` 并跳 `/dashboard`；强制改密时隐藏取消按钮。

- [ ] **Step 5: `AppLayout.vue` 用户菜单**

- 顶栏右侧：`display_name（角色 badge）` 下拉：修改密码 / 我的会话 / 我的 API Key / 用户管理（admin）/ 退出。
- 退出调用 `auth.logout()` 后 `router.push('/login')`。

- [ ] **Step 6: 构建**

Run: `cd frontend && npm run build:check`
Expected: PASS

### Task 20: OpenAPI、文档与全量验收

**Files:**
- Create: `cmd/apidoc/auth.go`
- Modify: `cmd/apidoc/main.go`, `README.md`, `README.zh-CN.md`, `ARCHITECTURE.md`, `CHANGELOG.md`, `conf/config.example.yaml`, `docs/design/README.md`
- Test: 全量命令

- [ ] **Step 1: OpenAPI**

`cmd/apidoc/auth.go` 按 `histsync.go` 的模式定义 `AuthLoginRequest/AuthMeResponse/UserDTO/UserCreateRequest/APIKeyCreateRequest` 与 paths；在 `cmd/apidoc/main.go` 注册（找到现有 `histsync`/`mirror` 注册点，追加 `registerAuth(spec)`）。

Run: `make api-doc`（或 `go run ./cmd/apidoc idl docs/openapi.json && cp docs/openapi.json internal/pkg/swagger/openapi.json`）
Expected: `docs/openapi.json` 含 `/api/v1/auth/login`、`/api/v1/users`。

- [ ] **Step 2: 配置样例**

`conf/config.example.yaml` 增加 `auth.session/login/password/bootstrap` 段（与 Task 17 的 yaml 一致），`auth.oidc` 保持原样。

- [ ] **Step 3: README / ARCHITECTURE**

- README「Ops & governance」能力表加 Identity 行；「Quick Start」加首次登录说明（bootstrap 密码 env / debug 日志一次性密码 / 强制改密）。
- README.zh-CN 同步。
- ARCHITECTURE 的鉴权段落改为：Provider 优先 → 会话 → OIDC → API Key；身份数据在 core。
- `docs/design/README.md` 把 `identity-and-access-design.md` 状态改为「E1 实施中」。

- [ ] **Step 4: CHANGELOG**

壳层顶部追加 v3.15.0：用户/会话/API Key/登录页/用户管理/审计身份；core v0.67.0 依赖；升级步骤（bootstrap → 建个人 Key → 移除共享 Key）。

- [ ] **Step 5: 全量门禁**

Run:
```bash
cd git-ferry-core && go test ./... && go vet ./... && gofmt -l .
cd ../git-ferry && go test ./... && go vet ./... && gofmt -l . && golangci-lint run
cd frontend && npm run build:check
```
Expected: 全部 PASS / 无输出。

- [ ] **Step 6: 手工验收**

按 spec 13.2 的 10 条逐条执行，记录在 `docs/design/identity-and-access-design.md` 的验收表或单独 `docs/quality-reports/`（该目录已 gitignore）。

- [ ] **Step 7: 收尾**

- `git diff --stat` 汇总 core/壳两个仓库的改动。
- 未经用户明确要求不 commit/push；向用户报告改动清单、测试结果、剩余风险（多实例限流、OIDC 无浏览器 Code Flow、E2 项目作用域未做）。

---

## Self-Review（计划自检）

**Spec 覆盖：**

| Spec 章节 | 任务 |
|---|---|
| 3.1 用户目录 | Task 5 |
| 3.2 会话 Cookie/CSRF | Task 6, 12, 13 |
| 3.3 API Key 生命周期 | Task 7, 15 |
| 3.4 全局角色绑定 | Task 3, 5 |
| 3.5 审计真实身份 | Task 1, 8, 16 |
| 3.6 兼容旧入口 | Task 12, 17 |
| 5 数据模型/迁移 | Task 1 |
| 6 core API | Task 5-9 |
| 7 鉴权链路 | Task 11-12 |
| 8 HTTP API | Task 13-15 |
| 9 安全细节 | Task 2, 6, 7, 12 |
| 10 审计 | Task 8, 16 |
| 11 前端 | Task 18-19 |
| 12 配置/Bootstrap | Task 17 |
| 13 测试/验收 | Task 20 |
| 14 发布顺序 | Task 10, 20 |

**占位扫描：** 已移除 `var _ = ...`、错误类型断言与“类似 Task N”；`Task 13` 的测试有完整代码。

**类型一致性：** `ValidateSession` 统一带 `idleTTL, absTTL`；`FindBootstrapAdmin` 在仓储/服务/壳层三处签名一致；`CreateUserInput/UpdateUserInput/UserFilter` 由 corebridge 别名透出。