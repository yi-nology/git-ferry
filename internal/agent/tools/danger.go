package tools

import (
	"context"
	"crypto/subtle"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/oekit/pkg/ctxscope"

	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// ToolSetPermissionMode 切换工具权限模式的工具名。
const ToolSetPermissionMode = "set_permission_mode"

// dangerCatalog 工具目录的**规范视图**:危险工具名的唯一来源。
//
// 它不是另一份手写清单 —— 危险标注写在注册处(repo.go 的 addDanger),
// 这里只是把同一份事实**取出来**给没有 Registry 实例的调用方
// (例如 internal/agent 的 system prompt 模板)。
//
// 之所以需要它:Registry 是按 service 构造的(每个进程/每个 handler 一份),
// 而提示词是**包级变量**、在 init 阶段就要成形,那时还没有任何 Registry。
// 工具名与危险标注都是**纯静态**的(不依赖 service),故用一份
// 不接 service 的目录注册表来派生,与真正的 Registry 用同一段注册代码 ⇒ 不会漂移。
var dangerCatalog = newCatalogRegistry()

// newCatalogRegistry 构造一份不接 service 的目录注册表。
//
// 只需要工具名与危险标记,故 svc 传 nil:工具的元信息(名字/描述)与 service 无关,
// 只有真正**执行**工具时才用到 svc(见 dangerGuard / 各工具实现)。
func newCatalogRegistry() *Registry {
	r := &Registry{byName: map[string]tool.InvokableTool{}, danger: map[string]bool{}}
	r.registerAll()
	return r
}

// DangerToolNames 全部危险工具名(排序)。
//
// **派生结果**:事实源是注册处(repo.go 的 addDanger 标注)。
// 供拿不到 Registry 实例的地方使用(如 system prompt 模板)。
func DangerToolNames() []string { return dangerCatalog.DangerToolNames() }

// IsDangerTool 该工具是否需要用户确认(危险工具)。
//
// **派生结果**:事实源是注册处(repo.go 的 addDanger 标注)。
func IsDangerTool(name string) bool { return dangerCatalog.IsDanger(name) }

// confirmRequiredPayload 返回给模型的"需要确认"标记。
// 模型应据此告知用户等待确认;真正执行由确认请求直达工具完成。
func confirmRequiredPayload(toolName, token, argsJSON string) string {
	var args map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		args = map[string]any{"raw": argsJSON}
	}
	return marshalJSON(map[string]any{
		"status":  "confirmation_required",
		"message": "该操作需要用户在界面上确认后才会执行,请告知用户已弹出确认请求,不要重复调用本工具",
		"tool":    toolName,
		"token":   token,
		"args":    args,
	})
}

// dangerGuard 危险工具统一入口:未确认 → 登记待确认并返回标记;确认后
// (handler 已 consume 并 MarkConsumed)→ 放行执行真实动作。
// preApprovalKey ctx 携带的预审批集(callID → 参数 JSON 原文)。
//
// 来源:agentloop 审批闸的 approve 决策。闸在挂起时刻已做角色/策略判定,
// 用户确认后引擎经 WithPreApproval 把获批动作放进 ctx,dangerGuard 见到
// 即放行——否则审批闸批准后 Handler 内部 dangerGuard 会**再次**要求确认,
// 死循环。参数做常量时间比对(与 confirm.go 的令牌口径一致)。
var preApprovalKey = ctxscope.NewKey[map[string]string]("git-ferry/tools.PreApproval")

// WithPreApproval 注入一次预审批(工具名 → 参数 JSON 原文)。
func WithPreApproval(ctx context.Context, toolName, argsJSON string) context.Context {
	m, _ := ctxscope.From(ctx, preApprovalKey)
	if m == nil {
		m = map[string]string{}
	}
	m[toolName] = argsJSON
	return ctxscope.With(ctx, preApprovalKey, m)
}

// preApproved 判该调用是否已被审批闸预放行(常量时间比对)。
func preApproved(ctx context.Context, toolName, argsJSON string) bool {
	m, _ := ctxscope.From(ctx, preApprovalKey)
	if m == nil {
		return false
	}
	saved, ok := m[toolName]
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(saved), []byte(argsJSON)) == 1
}

func (r *Registry) dangerGuard(ctx context.Context, toolName, argsJSON string, exec func(ctx context.Context, argsJSON string) (string, error)) (string, error) {
	// **角色闸门**:危险工具要写角色。
	//
	// 之前这些工具只是「因为 MCP 路径不注入会话 scope」才被挡住的 ——
	// 那是偶然,不是设计:一旦有人注入 scope、或新增一个没套本函数的写工具,
	// 天窗立刻成立(只读用户就能触发推送/写裁决)。
	role := authz.RoleFromContext(ctx)
	if !authz.CanWrite(role) {
		return marshalJSON(map[string]any{
			"status": "failed",
			"error":  "forbidden: 角色 " + string(role) + " 不能执行 " + toolName,
		}), nil
	}
	return r.dangerGuardConfirmed(ctx, toolName, argsJSON, exec)
}

// dangerGuardProject 项目作用域危险工具入口（E2-P2）。
//
// 先按资源 project_id 做 Decide（HTTP 同一套语义），再走确认/预审批链路。
// 项目 operator（全局 readonly）在这里被放行，而无项目授权者被拒绝 ——
// 这正是全局 role 闸门做不到、也不该做的那部分。
func (r *Registry) dangerGuardProject(ctx context.Context, toolName, argsJSON string, projectID uint, exec func(ctx context.Context, argsJSON string) (string, error)) (string, error) {
	if err := r.requireProjectWrite(ctx, toolName, projectID); err != nil {
		return marshalJSON(map[string]any{"status": "failed", "error": err.Error()}), nil
	}
	return r.dangerGuardConfirmed(ctx, toolName, argsJSON, exec)
}

// dangerGuardConfirmed 预审批 → 权限策略 → 会话确认。
func (r *Registry) dangerGuardConfirmed(ctx context.Context, toolName, argsJSON string, exec func(ctx context.Context, argsJSON string) (string, error)) (string, error) {
	// **预审批放行**:agentloop 审批闸已判 approve(角色/策略在闸时刻已判),
	// 经引擎 ApproveCall 的 ctx 注入;放行不再走 SetPending 交互确认。
	if preApproved(ctx, toolName, argsJSON) {
		return exec(ctx, argsJSON)
	}
	if act, denied := r.guardByPolicy(ctx, toolName); act == ActionDenied {
		return denied, nil
	}
	sc := ScopeFrom(ctx)
	if sc == nil {
		// 这条链路没有会话上下文 → 没法走「登记待确认 → 用户确认 → 执行」。
		// 现在的入口:CLI 与 AI 助手有会话 ✓;MCP 端点(无状态)没有 ✗。
		//
		// 错误信息要说清「怎么办」,而不是抛一个内部错误:
		// 操作者看到「会话上下文缺失」只会以为程序坏了。
		return marshalJSON(map[string]any{
			"status": "failed",
			"error": "该操作需要用户确认,但当前调用链路没有会话上下文(如 MCP 端点):" +
				"请改用 CLI 或 HTTP 接口执行(那里有完整的确认流程)",
		}), nil
	}
	if sc.ConsumeConsumed(toolName, argsJSON) {
		return exec(ctx, argsJSON)
	}
	token, err := sc.SetPending(toolName, argsJSON)
	if err != nil {
		return errJSON("登记确认请求失败", err), nil
	}
	// 把令牌带给装饰器/前端(经会话快照)
	sc.SetLastConfirm(toolName, token, argsJSON)
	return confirmRequiredPayload(toolName, token, argsJSON), nil
}

type runTaskInput struct {
	TaskKey string `json:"task_key" jsonschema:"要立即执行一次同步的任务 key"`
}

func (r *Registry) runTask(ctx context.Context, in runTaskInput) (string, error) {
	projectID, err := r.taskProjectID(ctx, in.TaskKey)
	if err != nil {
		return errJSON("解析任务项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "run_task", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in runTaskInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return marshalJSON(map[string]any{"status": "failed", "error": "参数解析失败: " + err.Error()}), nil
		}
		// 异步受理:同步执行可能分钟级,回合内同步等会占死会话闸,且
		// SSE 经代理 60s 一掐,ctx 级联取消会把执行拦腰打断(HTTP 侧 RunTask
		// 早已因此走异步)。nil=已受理,结果看执行历史。
		if err := r.svc.RunTaskAsync(in.TaskKey, "ai_agent", nil); err != nil {
			return marshalJSON(map[string]any{"status": "failed", "error": "触发同步失败: " + err.Error()}), nil
		}
		return marshalJSON(map[string]any{
			"status":   "accepted",
			"message":  "同步已受理(异步执行),用 list_sync_history 查询结果",
			"task_key": in.TaskKey,
		}), nil
	})
}

type connTestInput struct {
	Key string `json:"key" jsonschema:"仓库或平台 key"`
}

func (r *Registry) testRepoConnection(ctx context.Context, in connTestInput) (string, error) {
	projectID, err := r.repoProjectID(ctx, in.Key)
	if err != nil {
		return errJSON("解析仓库项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "test_repo_connection", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in connTestInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return marshalJSON(map[string]any{"connected": false, "error": "参数解析失败: " + err.Error()}), nil
		}
		res, err := r.svc.TestConnection(ctx, in.Key)
		if err != nil {
			return marshalJSON(map[string]any{"connected": false, "error": err.Error()}), nil
		}
		return marshalJSON(map[string]any{"connected": res.Success, "message": res.Message}), nil
	})
}

func (r *Registry) testPlatformConnection(ctx context.Context, in connTestInput) (string, error) {
	return r.dangerGuard(ctx, "test_platform_connection", marshalJSON(in), func(ctx context.Context, args string) (string, error) {
		var in connTestInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return marshalJSON(map[string]any{"connected": false, "error": "参数解析失败: " + err.Error()}), nil
		}
		res, err := r.svc.TestPlatformConnection(ctx, in.Key)
		if err != nil {
			return marshalJSON(map[string]any{"connected": false, "error": err.Error()}), nil
		}
		return marshalJSON(map[string]any{"connected": res.Connected, "message": res.Message}), nil
	})
}
