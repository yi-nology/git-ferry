package git_sync

import (
	"context"
	"encoding/json"
	"github.com/oekit/pkg/errors"
	"strings"
	"sync"

	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
	"github.com/yi-nology/git-ferry/biz/model/ai"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	hertzsse "github.com/hertz-contrib/sse"
	"github.com/oekit/pkg/ptrx"

	"github.com/yi-nology/git-ferry/internal/agent"
	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/pkg/response"

	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

var (
	agentRunnerMu sync.RWMutex
	agentRunnerFn func() *agent.Runner
)

// SetAgentRunner 注入 AI Runner(nil = AI 未启用)。
func SetAgentRunner(fn func() *agent.Runner) {
	agentRunnerMu.Lock()
	defer agentRunnerMu.Unlock()
	agentRunnerFn = fn
}

func getAgentRunner() *agent.Runner {
	agentRunnerMu.RLock()
	fn := agentRunnerFn
	agentRunnerMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

var (
	mcpSharedMu  sync.Mutex
	mcpSharedReg *tools.Registry
)

// MCPToolsRegistry 返回 MCP 端点的工具注册表解析器:与对话引擎共用
// **同一个** tools.Registry —— 权限策略(SetPolicy)与 ai_code_delegate
// 的委派任务板都要单源。旧实现 MCP 自建第二份注册表:进程级策略只对
// 引擎侧生效、MCP 派发的委派任务落在另一张任务板,HTTP 轮询端点查不到。
// 惰性解析:AI 热重建(设置页换后端)后拿到的是新引擎的注册表;
// AI 未启用时退回进程级共享实例(MCP 直连独立于 AI 是否启用,照常可用)。
func MCPToolsRegistry() func() *tools.Registry {
	return func() *tools.Registry {
		if r := getAgentRunner(); r != nil {
			if reg := r.ToolsRegistry(); reg != nil {
				return reg
			}
		}
		mcpSharedMu.Lock()
		defer mcpSharedMu.Unlock()
		if mcpSharedReg == nil {
			mcpSharedReg = tools.NewRegistry(GetSyncService())
		}
		return mcpSharedReg
	}
}

// AIStatus GET /api/v1/ai/status —— 前端探测 AI 是否可用。
func AIStatus(ctx context.Context, c *app.RequestContext) {
	r := getAgentRunner()
	if r == nil {
		response.Error(c, consts.StatusNotImplemented, "ai_disabled")
		return
	}
	// 后端信息:界面要能看出「现在跟谁说话」(内置助手 / 外部 coding agent),
	// 以及外部后端**装没装**(静态就位性,快;真正的握手在「测试连接」里做)。
	ready, readyMsg := r.Ready()
	response.Success(c, map[string]any{
		"enabled":       true,
		"model":         r.ModelName(),
		"backend":       r.BackendID(),
		"backend_label": r.BackendLabel(),
		"ready":         ready,
		"ready_msg":     readyMsg,
	})
}

// AITrace GET /api/v1/ai/trace?session_id= —— 会话执行轨迹(八问:
// Run 数 / 最慢工具 / 失败清单 / 暂停原因 / 终态错误 / Token 用量)。
//
// 数据源 = 进程内存 Collector:重启即清零(found=false),不落库;
// 外部 ACP 后端无此面(501 trace_unsupported)。
func AITrace(ctx context.Context, c *app.RequestContext) {
	sessionID := strings.TrimSpace(c.Query("session_id"))
	if sessionID == "" {
		response.BadRequest(c, "session_id 不能为空")
		return
	}
	r := getAgentRunner()
	if r == nil {
		response.Error(c, consts.StatusNotImplemented, "ai_disabled")
		return
	}
	probe, ok := r.Engine().(engine.TraceProbe)
	if !ok {
		response.Error(c, consts.StatusNotImplemented, "trace_unsupported")
		return
	}
	rep, found := probe.TraceReport(sessionID)
	if !found {
		// 会话在本进程无执行记录(不存在 / 进程重启过):空报告而非 404 ——
		// 前端把它当「暂无轨迹」渲染即可,不必把重启当错误。
		rep = engine.TraceReport{Failures: []engine.TraceFailure{}, Runs: []engine.TraceRun{}}
	}
	response.Success(c, rep)
}

// AIChat POST /api/v1/ai/chat —— SSE 流式响应。
// 事件:start(含 session_id)→ delta* / tool_start / tool_end / tool_confirm → done|error。
func AIChat(ctx context.Context, c *app.RequestContext) {
	// 角色**跟着 ctx 往后走**:助手链路的工具是进程内直调 core service,
	// 不过路由守卫 —— 工具层要自己判角色(尤其「强制推送」要 admin)。
	ctx = authz.WithRole(ctx, GetAuthRole(c))
	// Principal 一并注入:委派任务要绑派发者(轮询端点做属主校验)。
	if p, ok := GetPrincipal(c); ok {
		ctx = authz.WithPrincipal(ctx, p)
	}
	r := getAgentRunner()
	if r == nil {
		response.Error(c, consts.StatusNotImplemented, "ai_disabled")
		return
	}
	var req ai.AIChatRequest
	if err := c.BindAndValidate(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 校验前置:先建会话后校验会让空消息请求留下垃圾会话。
	// 确认与授权两条回传路径都不带业务消息(消息仅要求非空占位)。
	if req.ConfirmedToolCall == nil && req.PermissionCall == nil && strings.TrimSpace(req.Message) == "" {
		response.BadRequest(c, "message 不能为空")
		return
	}

	// 授权回传路径(外部 agent 的 session/request_permission):
	// **不需要会话存在** —— 待授权状态在 agent 进程侧,不在 git-ferry 会话上。
	// 会话过期时也不该让用户点的授权白点。
	if req.PermissionCall != nil {
		err := r.RespondPermission(ctx, ptrx.Deref(req.SessionId, ""),
			req.PermissionCall.RequestId, req.PermissionCall.OptionId)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		response.Success(c, map[string]any{"ok": true})
		return
	}

	store := r.Sessions()
	var sess *agent.Session
	if ptrx.Deref(req.SessionId, "") == "" {
		sess = store.Create()
	} else {
		var err error
		sess, err = store.Get(ptrx.Deref(req.SessionId, ""))
		if err != nil {
			response.Error(c, consts.StatusNotFound, "会话不存在或已过期,请重新开始")
			return
		}
	}

	stream := hertzsse.NewStream(c)
	publish := func(ev agent.Event) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		if err := stream.Publish(&hertzsse.Event{Event: ev.Type, Data: b}); err != nil {
			return false // 客户端断开
		}
		return true
	}

	// 确认路径(双路):
	//   a. legacy Confirmer——宿主 PendingConfirm 令牌(会话内存态);
	//   b. CallApprover——agentloop 审批闸挂起的 callID(检查点持久化,
	//      跨重启可恢复)。a 路报「无待确认」时回退 b 路:审批闸形态下
	//      挂起态不在 SessionStore,令牌字段承载的是 callID。
	if req.ConfirmedToolCall != nil {
		out, err := r.ExecuteConfirmed(ctx, sess, req.ConfirmedToolCall.Tool, req.ConfirmedToolCall.Token)
		if err == nil {
			publish(agent.Event{Type: "tool_end", Tool: req.ConfirmedToolCall.Tool, Result: strutil.TruncateRunes(out, 600)})
			publish(agent.Event{Type: "done"})
			return
		}
		approver, ok := r.Engine().(engine.CallApprover)
		if !ok || !errors.Is(err, agent.ErrNoPending) {
			if !publish(agent.Event{Type: "error", Content: confirmErrText(err)}) {
				return
			}
			publish(agent.Event{Type: "done"})
			return
		}
		// b 路:callID 续跑(事件流与 Run 同词表,前端零改动)。
		events, cancel, aerr := approver.ApproveCall(ctx, sess, req.ConfirmedToolCall.Token)
		if aerr != nil {
			if !publish(agent.Event{Type: "error", Content: confirmErrText(aerr)}) {
				return
			}
			publish(agent.Event{Type: "done"})
			return
		}
		defer cancel()
		for ev := range events {
			if !publish(ev) {
				cancel()
				return
			}
		}
		return
	}

	events, cancel, err := r.Run(ctx, sess, req.Message)
	if err != nil {
		if errors.Is(err, agent.ErrBusy) {
			response.Error(c, consts.StatusTooManyRequests, agent.ErrBusy.Error())
			return
		}
		response.InternalError(c, err.Error())
		return
	}

	defer cancel()
	for ev := range events {
		if !publish(ev) {
			cancel() // 客户端断开:立即终止模型流与事件发送,释放信号量,不再烧 token
			return
		}
	}
}

func confirmErrText(err error) string {
	switch {
	case errors.Is(err, agent.ErrNoPending), errors.Is(err, agent.ErrConfirmMismatch):
		return "确认请求无效或已过期,请重新发起"
	case errors.Is(err, agent.ErrConfirmExpired):
		return "确认已超时(5 分钟),请重新发起"
	default:
		return "执行失败: " + err.Error()
	}
}

// AICancelSession POST /api/v1/ai/session/cancel?session_id=xxx —— 跨副本取消。
// cluster 形态:取消信号落 PG,worker(可能在另一副本)在安全点收场;
// 单机形态不支持(501):断开即 ctx 取消,已覆盖单机语义。
// 路由挂 WriteGuard:取消是写动作(终止执行 = 动共享资源),只读角色不得操作。
func AICancelSession(ctx context.Context, c *app.RequestContext) {
	sessionID := strings.TrimSpace(c.Query("session_id"))
	if sessionID == "" {
		response.BadRequest(c, "session_id 不能为空")
		return
	}
	r := getAgentRunner()
	if r == nil {
		response.Error(c, consts.StatusNotImplemented, "ai_disabled")
		return
	}
	canceller, ok := r.Engine().(engine.SessionCanceller)
	if !ok {
		response.Error(c, consts.StatusNotImplemented, "cancel_unsupported")
		return
	}
	if err := canceller.CancelSession(ctx, sessionID); err != nil {
		response.Error(c, consts.StatusInternalServerError, err.Error())
		return
	}
	response.Success(c, map[string]any{"session_id": sessionID, "cancelled": true})
}
