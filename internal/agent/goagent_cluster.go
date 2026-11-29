// goagent_cluster.go 内置后端的 cluster 形态:执行面在 goagent-runtime
// cluster(PG 多副本 worker 池,任务板认领 + 租约 + 事件面协调),本副本
// 只做投递、事件映射与确认续跑。与单机形态(goagent_engine.go)的差异
// 全部有据:
//
//   - 流式 delta:worker 侧 emitDelta 在 Joint+无 Bus 下按上游口径丢弃
//     ⇒ cluster 无 token 级流式,终答以单条 delta 回传;
//   - 事件面真相在 PG:Run/Approve 直接轮询 Events().ListAfter(投递前
//     基线游标)映射 SSE,顺序确定(结果事件 ID 最大);Observer 只喂
//     trace 投影(启动时从事件面重放,轨迹跨重启可重建);
//   - 审批闸跑在 worker(无请求 ctx):角色/权限档经 ai_session_authz 表
//     传输(投递前写入,闸内 ctx 取不到时回读,fail-closed);
//   - 会话历史/挂起态在 PG:重建(RebuildSession)与挂起期消息暂存
//     (ai_session_parked)都走本副本自有 pgxpool。
//
// 确认链路:危险工具在 worker 侧被闸挂起 ⇒ SSE tool_confirm(Token=callID)
// ⇒ 用户确认经 ApproveCall 在**本副本**走标准施加面(loop.Approve →
// PG 副作用闸),与单机语义一致;ExecuteConfirmed 恒返回 ErrNoPending
// 触发 handler 回退 ApproveCall —— 直达执行会绕过 PG 闸,cluster 禁用。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/oagentkit/agent/roundguard"
	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/taskboard"
	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/chat"
	"github.com/yi-nology/goagent-runtime/cluster"
	"github.com/yi-nology/goagent-runtime/pgstore"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/trace"

	"github.com/yi-nology/git-ferry/internal/agent/engine"
	"github.com/yi-nology/git-ferry/internal/agent/engine/delegate"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"

	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
)

const (
	// clusterPollInterval 事件面轮询步长(SSE 事件延迟上界)。
	clusterPollInterval = 150 * time.Millisecond
	// clusterRunTimeout 单轮投递等待上界(模型长回合 + 排队认领)。
	clusterRunTimeout = 10 * time.Minute
	// clusterCloseTimeout 优雅收尾预算(超时由 CloseGraceful 内部回落取消)。
	clusterCloseTimeout = 3 * time.Second
)

// clusterEngine 见文件头注释。
type clusterEngine struct {
	reg *tools.Registry
	// pipe 确认续跑侧工具管线(本副本 pool 的 effects;与 worker 侧管线
	// 指向同一张 PG 副作用表 ⇒ 幂等闸跨面同源)。
	pipe *pipeline.Pipeline
	cl   *cluster.Cluster
	// pgres 本副本的 pgstore 门面(快照/账本/事件/副作用)。
	pgres   *pgstore.Store
	snap    *pgstore.SnapStore
	journal *pgstore.JournalStore
	pool    *pgxpool.Pool
	parked  *pgParked
	model   *goagentModel
	budget  roundguard.Budget
	// memManifest 记忆摘要。⚠️ cluster 的 System 在 Start 时定格,
	// SetMemory 热更新对 worker 不生效(重启生效),见 SetMemory 注释。
	memManifest string
	modelName   string
	locks       map[string]chan struct{}
	mu          sync.Mutex
	tr          *trace.Collector
	// stop cluster worker 生命周期(随 Close 取消)。
	stop context.CancelFunc
}

// NewGoagentClusterEngine 生产构造:OpenAI 兼容模型 + PG 连接串。
// dsn 为空报错(fail fast:空 DSN = 无处安放会话与租约)。
func NewGoagentClusterEngine(cfg *Config, apiKey string, svc tools.SyncService, dsn string) (engine.Engine, error) {
	cm, err := openai.NewChatModel(context.Background(), &openai.ChatModelConfig{
		APIKey:      apiKey,
		BaseURL:     cfg.BaseURL,
		Model:       cfg.Model,
		Temperature: ptrF32(cfg.Temperature),
		MaxTokens:   &cfg.MaxTokens,
		Timeout:     time.Duration(cfg.TimeoutSeconds) * time.Second,
	})
	if err != nil {
		return nil, errors.Wrap(err, "构建模型失败")
	}
	return NewGoagentClusterEngineWithModel(cfg, cm, tools.NewRegistry(svc), dsn)
}

// NewGoagentClusterEngineWithModel 测试构造:注入 eino 模型。
func NewGoagentClusterEngineWithModel(cfg *Config, cm model.BaseModel[*schema.Message], reg *tools.Registry, dsn string) (engine.Engine, error) {
	if cfg == nil {
		cfg = &Config{}
	}
	if dsn == "" {
		return nil, errors.New("cluster DSN 为空(空串 = 无处安放会话与租约)")
	}
	proj, infos, err := projectTools(reg)
	if err != nil {
		return nil, err
	}

	// 本副本自有连接池:search_path 必须与 cluster 同 schema ——
	// 只在 cluster.New 里切 schema 而本副本读写走缺省,等于读不到表。
	pcfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.Wrap(err, "解析 PG 连接串失败")
	}
	if pcfg.ConnConfig.RuntimeParams == nil {
		pcfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	pcfg.ConnConfig.RuntimeParams["search_path"] = cluster.DefaultSchema
	ctx, stop := context.WithCancel(context.Background())
	pool, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		stop()
		return nil, errors.Wrap(err, "连接 PG 失败")
	}
	if err := ensureClusterTables(ctx, pool); err != nil {
		pool.Close()
		stop()
		return nil, err
	}

	pgres := pgstore.NewStore(pool)
	pipe, err := pipeline.New(pgres.Effects(), 30*time.Second, proj)
	if err != nil {
		pool.Close()
		stop()
		return nil, errors.Wrap(err, "构建工具施加管线失败")
	}
	e := &clusterEngine{
		reg:         reg,
		pipe:        pipe,
		pgres:       pgres,
		snap:        pgres.Snapshots(),
		journal:     pgres.Journal(),
		pool:        pool,
		parked:      &pgParked{pool: pool},
		model:       newGoagentModel(cm, infos),
		budget:      roundguard.Budget{MaxRounds: defaultMaxRounds},
		memManifest: cfg.MemoryManifest,
		modelName:   cfg.Model,
		locks:       map[string]chan struct{}{},
		tr:          trace.NewCollector(),
		stop:        stop,
	}
	cl, err := cluster.New(ctx, cluster.Config{
		Model:  e.model,
		Tools:  proj,
		System: BuildPrompt(e.memManifest),
		Budget: e.budget,
		// Observer 只喂 trace 投影:SSE 事件走 Run/Approve 的同步轮询
		// (顺序确定),两者不共路 ⇒ 不会重复计数。
		Observer:     func(ev eventbus.Event) { e.tr.Handle(ev) },
		ApprovalGate: e.approvalGate,
		// 事件转发步长:trace 新鲜度上界( SSE 不依赖它)。
		PollInterval: 200 * time.Millisecond,
	}, dsn)
	if err != nil {
		pool.Close()
		stop()
		return nil, err
	}
	if err := cl.Start(ctx); err != nil {
		pool.Close()
		stop()
		return nil, errors.Wrap(err, "启动 cluster worker 池失败")
	}
	e.cl = cl
	return e, nil
}

// ensureClusterTables 本副本自有表(幂等):会话授权面 + 挂起期消息暂存。
// cluster 参考表由 cluster.New 的 pgstore.EnsureSchema 负责,不重复建。
func ensureClusterTables(ctx context.Context, pool *pgxpool.Pool) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS ai_session_authz (
			session_id TEXT PRIMARY KEY,
			role       TEXT NOT NULL DEFAULT '',
			perm_mode  TEXT NOT NULL DEFAULT '',
			updated_at BIGINT NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS ai_session_parked (
			session_id TEXT PRIMARY KEY,
			message    TEXT NOT NULL,
			updated_at BIGINT NOT NULL DEFAULT 0
		)`,
	} {
		if _, err := pool.Exec(ctx, ddl); err != nil {
			return errors.Wrap(err, "初始化 cluster 自有表失败")
		}
	}
	return nil
}

// ID 后端标识:与单机同名(它就是内置后端的集群形态,不是另一种后端)。
func (e *clusterEngine) ID() string { return "internal" }

// Label 展示名(界面要能看出跑在集群上)。
func (e *clusterEngine) Label() string { return "内置助手 (cluster)" }

// ModelName 展示用模型名。
func (e *clusterEngine) ModelName() string { return e.modelName }

// SetPolicy 注入工具权限策略(worker 与本副本共用同一 reg 派生的闸)。
func (e *clusterEngine) SetPolicy(p *tools.Policy) {
	if e.reg != nil {
		e.reg.SetPolicy(p)
	}
}

// SetDelegator 注入外部 coding agent 委派执行器(可选)。
func (e *clusterEngine) SetDelegator(d delegate.Runner) {
	if e.reg != nil {
		e.reg.SetDelegator(d)
	}
}

// HasDelegator 是否装配了委派执行器(诊断用)。
func (e *clusterEngine) HasDelegator() bool {
	return e.reg != nil && e.reg.HasDelegator()
}

// DelegateStatus 查委派任务状态。
func (e *clusterEngine) DelegateStatus(taskID string) (map[string]any, bool) {
	if e.reg == nil {
		return nil, false
	}
	return e.reg.DelegateStatus(taskID)
}

// SetMemory 注入记忆库与 prompt 摘要。
// ⚠️ 与单机的差异:worker 的 System 在 Start 时定格,此处热更新只影响
// 本副本的确认续跑面与下次重启 —— cluster 形态的记忆更新需重启生效。
func (e *clusterEngine) SetMemory(mem tools.MemStore, manifest string) {
	if e.reg != nil {
		e.reg.SetMemoryStore(mem)
	}
	e.memManifest = manifest
}

// ExecuteConfirmed cluster 形态没有「直达执行」:确认一律走 ApproveCall
// (标准施加面,过 PG 副作用闸)—— 直达执行在本副本跑工具会绕开闸。
// 恒返回 ErrNoPending 触发 handler 回退 ApproveCall(前端零改动)。
func (e *clusterEngine) ExecuteConfirmed(context.Context, engine.Session, string, string) (string, error) {
	return "", ErrNoPending
}

// Close 优雅收尾(在途执行自然收场,超时回落取消)→ 取消生命周期 ctx →
// 关本副本连接池。幂等由 cluster.CloseGraceful 的 CAS 保证。
func (e *clusterEngine) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), clusterCloseTimeout)
	defer cancel()
	if err := e.cl.CloseGraceful(ctx); err != nil {
		// 超时已内部回落取消语义(在途封口、任务留待接管),如实记日志。
		logger.Warn("cluster 优雅收尾超时,已回落取消语义", "error", err)
	}
	if e.stop != nil {
		e.stop()
	}
	if e.pool != nil {
		e.pool.Close()
	}
	return nil
}

// lockFor 取(或建)会话串行闸(与单机同口径:同会话并发排队)。
func (e *clusterEngine) lockFor(id string) chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	lk, ok := e.locks[id]
	if !ok {
		lk = make(chan struct{}, 1)
		e.locks[id] = lk
	}
	return lk
}

// ---- 挂起期消息暂存(PG,跨副本可见;语义与 agentstore.ParkedStore 同源) ----

// pgParked 挂起期消息暂存:审批挂起期间用户发来的消息落这里,批准续跑
// 完成后投递。独立于检查点 Fields(loop commit 整体覆写 Fields)。
type pgParked struct {
	pool *pgxpool.Pool
}

// Park 暂存(同会话覆盖:最新意图为准)。
func (p *pgParked) Park(ctx context.Context, sessionID, message string) error {
	if sessionID == "" {
		return errors.New("cluster 暂存会话 ID 为空")
	}
	_, err := p.pool.Exec(ctx,
		`INSERT INTO ai_session_parked (session_id, message, updated_at)
		 VALUES ($1, $2, extract(epoch from now())::bigint)
		 ON CONFLICT (session_id) DO UPDATE SET
		   message = EXCLUDED.message, updated_at = EXCLUDED.updated_at`,
		sessionID, message)
	if err != nil {
		return errors.Wrap(err, "暂存消息失败", "session", sessionID)
	}
	return nil
}

// Parked 取暂存;无记录返回 ("", false, nil)。
func (p *pgParked) Parked(ctx context.Context, sessionID string) (string, bool, error) {
	var message string
	err := p.pool.QueryRow(ctx,
		`SELECT message FROM ai_session_parked WHERE session_id = $1`, sessionID).Scan(&message)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, errors.Wrap(err, "读取暂存失败", "session", sessionID)
	}
	return message, true, nil
}

// Clear 清除暂存(投递后)。
func (p *pgParked) Clear(ctx context.Context, sessionID string) error {
	if _, err := p.pool.Exec(ctx,
		`DELETE FROM ai_session_parked WHERE session_id = $1`, sessionID); err != nil {
		return errors.Wrap(err, "清除暂存失败", "session", sessionID)
	}
	return nil
}

// ---- 会话授权面(角色/权限档:投递时写,worker 闸回读) ----

// writeAuthz 投递前落会话授权面。worker 侧的审批闸拿不到请求 ctx,
// 这张表是它判定角色/权限档的唯一来源(见 approvalGate)。
func (e *clusterEngine) writeAuthz(ctx context.Context, sessionID, role, permMode string) error {
	_, err := e.pool.Exec(ctx,
		`INSERT INTO ai_session_authz (session_id, role, perm_mode, updated_at)
		 VALUES ($1, $2, $3, extract(epoch from now())::bigint)
		 ON CONFLICT (session_id) DO UPDATE SET
		   role = EXCLUDED.role, perm_mode = EXCLUDED.perm_mode, updated_at = EXCLUDED.updated_at`,
		sessionID, role, permMode)
	if err != nil {
		return errors.Wrap(err, "落会话授权面失败", "session", sessionID)
	}
	return nil
}

// readAuthz 读会话授权面;found=false = 无记录(异常:投递前必写)。
func (e *clusterEngine) readAuthz(ctx context.Context, sessionID string) (role, permMode string, found bool, err error) {
	err = e.pool.QueryRow(ctx,
		`SELECT role, perm_mode FROM ai_session_authz WHERE session_id = $1`,
		sessionID).Scan(&role, &permMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, errors.Wrap(err, "读会话授权面失败", "session", sessionID)
	}
	return role, permMode, true, nil
}

// permScope 只带权限档的最小 SessionScope:worker 闸里把 ai_session_authz
// 回读的档位喂给 PolicyVerdict。其余能力在 worker 侧本就不存在(确认链路
// 只在本副本执行)——如实返回存不住/空,不假装成功。
type permScope struct {
	mode string
}

func (permScope) SetPending(string, string) (string, error) {
	return "", errors.New("permScope: 无会话确认面")
}
func (permScope) ConsumeConsumed(string, string) bool   { return false }
func (permScope) MarkConsumed(string, string)           {}
func (permScope) SetLastConfirm(string, string, string) {}
func (permScope) LastConfirm() (string, string, string) { return "", "", "" }
func (permScope) SetPermissionMode(string) bool         { return false }
func (p permScope) PermissionMode() string              { return p.mode }

var _ tools.SessionScope = permScope{}

// approvalGate 危险工具执行前的三态审批闸(cluster 版)。判定顺序与单机
// 同源(角色 → 策略档 → suspend),差异只在数据来源:
//   - 角色:ctx **显式**带了就用它(确认续跑面);worker 路径 ctx 没带
//     角色(缺省 readonly 是兜底不是事实)⇒ 回读 ai_session_authz;
//     读失败 fail-closed 上抛本轮失败;
//   - 权限档:ctx scope 有取 scope 的,否则同样回读授权面;
//   - 授权面无记录且 ctx 也没带角色 ⇒ 无法证明获准 ⇒ 拒绝(不放行)。
//
// ★ 为什么必须用 RoleFromContextOk 而不是 RoleFromContext:后者缺省回落
// readonly(安全侧兜底),worker 的 lease ctx 永远「看起来是 readonly」——
// 用它判断会永远不回读授权面,admin 的会话在 worker 侧全被误拒(实测踩过)。
func (e *clusterEngine) approvalGate(ctx context.Context, sessionID string, call chat.ToolCall) (agentloop.Approval, error) {
	role, hasRole := authz.RoleFromContextOk(ctx)
	permMode := ""
	if sc := tools.ScopeFrom(ctx); sc != nil {
		permMode = sc.PermissionMode()
	}
	if !hasRole || permMode == "" {
		r, m, found, err := e.readAuthz(ctx, sessionID)
		if err != nil {
			return agentloop.ApprovalDeny, err // 读不到授权面 ⇒ 不可证明获准
		}
		if found {
			// ctx 显式带了角色时绝不用授权面抬权(readonly 请求不能
			// 因为同会话早前是 admin 就变可写)。
			if !hasRole {
				role = authz.Role(r)
			}
			if permMode == "" {
				permMode = m
			}
		}
	}
	if !authz.CanWrite(role) {
		return agentloop.ApprovalDeny, nil
	}
	if permMode != "" {
		ctx = tools.WithScope(ctx, permScope{mode: permMode})
	}
	if act, _ := e.reg.PolicyVerdict(ctx, call.Name); act == tools.ActionDenied {
		logger.Info("cluster 审批闸拒绝(策略档)", "tool", call.Name, "session", sessionID)
		return agentloop.ApprovalDeny, nil
	}
	return agentloop.ApprovalSuspend, nil
}

// ---- 投递与事件映射 ----

// clusterRunState 一轮消费的可变状态(错误文本/计量累计)。
type clusterRunState struct {
	lastErr string
	usage   engine.Usage
}

// Run 投递一轮对话。同步前置(读快照/落授权面/记基线/投递)的错误以
// Go error 返回(HTTP 层给 4xx/5xx);流内错误走 error 事件。
// 事件从 PG 事件面同步轮询(顺序确定,结果事件 ID 最大),不依赖 Observer。
func (e *clusterEngine) Run(ctx context.Context, sess engine.Session, in engine.Input) (<-chan engine.Event, context.CancelFunc, error) {
	ctx, cancel := context.WithCancel(ctx)
	out := make(chan engine.Event, 64)
	emit := func(ev engine.Event) {
		select {
		case out <- ev:
		case <-ctx.Done():
		}
	}
	sessionID := sess.SessionID()

	snap, lerr := e.snap.Load(ctx, sessionID)
	if lerr != nil && !errors.Is(lerr, checkpoint.ErrNotFound) {
		cancel()
		return nil, nil, errors.Wrap(lerr, "读会话快照失败", "session", sessionID)
	}
	// 挂起期消息暂存:进 Run 前会话已挂起 ⇒ 本消息未入历史,不存会丢
	// (worker 对挂起会话短路,消息不会被处理;批准后由 ApproveCall 投递)。
	if lerr == nil && snap.Status == agentloop.StatusAwaitingApproval && in.Message != "" {
		if perr := e.parked.Park(ctx, sessionID, in.Message); perr != nil {
			logger.Warn("挂起期消息暂存失败", "error", perr, "session", sessionID)
		}
	}
	if err := e.writeAuthz(ctx, sessionID, string(authz.RoleFromContext(ctx)), sess.PermissionMode()); err != nil {
		cancel()
		return nil, nil, err
	}
	// 基线在投递前:本轮结果事件必然在它之后(事件 ID 单调无空洞)。
	since, err := e.cl.ResultCursor(ctx)
	if err != nil {
		cancel()
		return nil, nil, errors.Wrap(err, "读事件面水位线失败")
	}
	if err := e.cl.Submit(ctx, sessionID, in.Message); err != nil {
		cancel()
		if errors.Is(err, taskboard.ErrTaken) {
			return nil, nil, engine.ErrBusy // 同会话正被某副本执行
		}
		return nil, nil, errors.Wrap(err, "投递会话任务失败", "session", sessionID)
	}

	async.GoSafe(func() {
		defer close(out)
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				emit(engine.Event{Type: engine.EventError, Content: fmt.Sprintf("内部错误: %v", rec)})
				logger.Error("cluster agent panic", "panic", rec, "session", sessionID)
			}
		}()
		e.consumeRun(ctx, sess, since, emit)
	})
	return out, cancel, nil
}

// consumeRun 轮询事件面直到结果事件(或超时/取消),逐条映射 SSE。
func (e *clusterEngine) consumeRun(ctx context.Context, sess engine.Session, since uint64, emit func(engine.Event)) {
	sessionID := sess.SessionID()
	cursor := since
	deadline := time.Now().Add(clusterRunTimeout)
	st := &clusterRunState{}
	for {
		if ctx.Err() != nil {
			// 消费方断开:静默收敛(事件面是真相,快照已持久化)。
			return
		}
		if time.Now().After(deadline) {
			emit(engine.Event{Type: engine.EventError, Content: "集群执行超时(等待结果超过 10 分钟)"})
			return
		}
		evs, err := e.cl.Events().ListAfter(ctx, cursor, 200)
		if err != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(err)})
			return
		}
		for i := range evs {
			ev := &evs[i]
			if ev.ID > cursor {
				cursor = ev.ID
			}
			if ev.SessionID != sessionID {
				continue
			}
			if e.mapClusterEvent(ctx, sess, ev, st, emit) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(clusterPollInterval):
		}
	}
}

// mapClusterEvent 一条事件面事件 → SSE;返回 true = 本轮结束(结果事件)。
// 词表与单机一致:start 由 Runner 发;这里只出 delta/tool_*/confirm/error/done。
func (e *clusterEngine) mapClusterEvent(ctx context.Context, sess engine.Session, ev *eventbus.Event, st *clusterRunState, emit func(engine.Event)) bool {
	payload := ev.Payload
	switch ev.Type {
	case agentloop.EventToolCall:
		emit(engine.Event{
			Type: engine.EventToolStart,
			Tool: payloadString(payload, "tool"),
			Args: strutil.Truncate(payloadString(payload, "args"), 300),
		})
	case agentloop.EventToolResult:
		emit(engine.Event{
			Type:   engine.EventToolEnd,
			Tool:   payloadString(payload, "tool"),
			Result: strutil.Truncate(payloadString(payload, "content"), 600),
		})
	case agentloop.EventRoundStart:
		// 计量随轮次事件回传(PG JSON 往返后数字是 float64)。
		if u, ok := payloadUsage(payload["usage"]); ok {
			st.usage.InputTokens += u.InputTokens
			st.usage.OutputTokens += u.OutputTokens
		}
	case agentloop.EventSessionState:
		if payloadString(payload, "status") == contract.StatusFailed {
			st.lastErr = payloadString(payload, "error")
		}
	case cluster.ResultEventType:
		res, err := decodeClusterResult(payload)
		if err != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(err)})
			return true
		}
		e.emitTerminal(ctx, sess, res.Status, res.Final, res.Uncertain, st, emit)
		return true
	}
	return false
}

// emitTerminal 终态统一出口:Run 的结果事件与 Approve 的返回值共用。
// succeeded 以单条 delta 回传终答(cluster 无 token 级流式,见文件头)。
func (e *clusterEngine) emitTerminal(ctx context.Context, sess engine.Session, status, final string, uncertain []string, st *clusterRunState, emit func(engine.Event)) {
	switch status {
	case contract.StatusSucceeded:
		if strings.TrimSpace(final) != "" {
			sess.Append("assistant", final)
			emit(engine.Event{Type: engine.EventDelta, Content: final})
		}
		done := engine.Event{Type: engine.EventDone, Usage: &st.usage}
		if len(uncertain) > 0 {
			done.Content = fmt.Sprintf("警告: %d 个工具结果未知(需对账后才能重试)", len(uncertain))
		}
		emit(done)
	case agentloop.StatusAwaitingApproval:
		// 挂起确认卡:Token=callID(快照历史里未答复的那个调用)。
		ev := engine.Event{Type: engine.EventToolConfirm}
		if snap, err := e.snap.Load(ctx, sess.SessionID()); err == nil {
			if call, callID, ok := pendingFromSnapshot(snap); ok {
				ev.Token = callID
				ev.Tool = call.Name
				ev.Args = strutil.Truncate(call.Arguments, 300)
			}
		}
		if ev.Token == "" {
			// 快照读不到(PG 抖动/已被清):卡照发,Token 空由前端当错误
			// 呈现 —— 比静默不发可诊断。
			logger.Warn("cluster 挂起确认卡缺 callID", "session", sess.SessionID())
		}
		emit(ev)
		emit(engine.Event{Type: engine.EventDone})
	case contract.StatusFailed:
		msg := st.lastErr
		if msg == "" {
			msg = "集群执行失败"
		}
		emit(engine.Event{Type: engine.EventError, Content: msg})
	case contract.StatusTimedOut:
		if final != "" {
			emit(engine.Event{Type: engine.EventDelta, Content: final})
		}
		emit(engine.Event{Type: engine.EventDone, Usage: &st.usage})
	default:
		emit(engine.Event{Type: engine.EventError,
			Content: fmt.Sprintf("集群执行结束(状态 %s)", status)})
	}
}

// ---- 确认续跑 ----

// ApproveCall 落「批准」决策并续跑挂起中的会话:本副本构造 loop
// (Store/Joint/Journal 全在 PG),loop.Approve 走标准施加面(过 PG
// 副作用闸);事件随 Joint 落 PG 后**同步排干**映射 SSE(不等 Observer,
// 顺序确定)。批准成功后投递挂起期暂存消息(与单机同语义)。
func (e *clusterEngine) ApproveCall(ctx context.Context, sess engine.Session, callID string) (<-chan engine.Event, context.CancelFunc, error) {
	if callID == "" {
		return nil, nil, errors.New("缺少待确认调用 ID")
	}
	ctx, cancel := context.WithCancel(ctx)
	out := make(chan engine.Event, 64)
	emit := func(ev engine.Event) {
		select {
		case out <- ev:
		case <-ctx.Done():
		}
	}
	sessionID := sess.SessionID()
	call, ok := pendingCallFromStore(ctx, e.snap, sessionID, callID)
	if !ok {
		cancel()
		return nil, nil, errors.New("待确认调用在会话里找不到(可能已过期),请重新发起")
	}
	since, err := e.cl.ResultCursor(ctx)
	if err != nil {
		cancel()
		return nil, nil, errors.Wrap(err, "读事件面水位线失败")
	}

	async.GoSafe(func() {
		defer close(out)
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				emit(engine.Event{Type: engine.EventError, Content: fmt.Sprintf("内部错误: %v", rec)})
				logger.Error("cluster approve panic", "panic", rec, "session", sessionID)
			}
		}()
		// 每会话串行:与本副本的 Run 排队(跨副本由任务板+序号闸裁决)。
		lk := e.lockFor(sessionID)
		select {
		case lk <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-lk }()

		// 预审批注入:闸时刻已判角色/策略,用户已确认 ⇒ dangerGuard 放行
		// (防续跑对同一调用二次确认死循环)。
		actx := tools.WithPreApproval(ctx, call.Name, call.Arguments)
		loop, lerr := agentloop.New(agentloop.Config{
			Model:   e.model,
			Tools:   e.pipe,
			Store:   e.snap,
			Joint:   e.pgres,
			Journal: e.journal,
			Budget:  e.budget,
			System:  BuildPrompt(e.memManifest),
			// 审批闸:续跑中再遇危险工具同样挂起(与 worker 侧同源)。
			ApprovalGate: e.approvalGate,
			OnEmitError: func(err error) {
				logger.Warn("cluster 事件发射失败", "error", err)
			},
			ForceFinalPrompt: "回合预算已用尽:请基于已收集的信息立即给出最终回答,不要再调用工具。",
		})
		if lerr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(lerr)})
			return
		}
		st := &clusterRunState{}
		res, aerr := loop.Approve(actx, sessionID, callID, true)
		// Approve 返回前事件已随 Joint 提交 ⇒ 同步排干(工具卡/状态事件)。
		e.drainSince(ctx, sessionID, &since, func(ev *eventbus.Event) bool {
			return e.mapClusterEvent(ctx, sess, ev, st, emit)
		})
		if aerr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(aerr)})
			return
		}
		if res == nil {
			emit(engine.Event{Type: engine.EventError, Content: "确认续跑无结果(不应发生)"})
			return
		}
		// 先发**本轮**(批准续跑)终态 —— 暂存投递是下一轮,不能吞掉本轮
		// 的终答/完成事件(与单机同序:main done 在前、暂存在后)。
		e.emitTerminal(ctx, sess, res.Status, res.Final, res.Uncertain, st, emit)
		if res.Status != contract.StatusSucceeded {
			return
		}
		// 挂起期暂存投递:批准收口后把挂起期间的消息作为续跑输入
		// (事件走同一 SSE 流,用户感一致,消息不丢)。
		parked, has, perr := e.parked.Parked(ctx, sessionID)
		if perr != nil {
			logger.Warn("读取暂存失败", "error", perr, "session", sessionID)
			return
		}
		if !has || parked == "" {
			return
		}
		if cerr := e.parked.Clear(ctx, sessionID); cerr != nil {
			logger.Warn("清除暂存失败", "error", cerr, "session", sessionID)
		}
		logger.Info("投递挂起期暂存消息", "session", sessionID)
		pres, prerr := loop.Run(actx, sessionID, parked)
		e.drainSince(ctx, sessionID, &since, func(ev *eventbus.Event) bool {
			return e.mapClusterEvent(ctx, sess, ev, st, emit)
		})
		if prerr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(prerr)})
			return
		}
		if pres != nil {
			e.emitTerminal(ctx, sess, pres.Status, pres.Final, pres.Uncertain, st, emit)
		}
	})
	return out, cancel, nil
}

// drainSince 把基线之后本会话的已入库事件同步排干(handle 返回 true 提前结束)。
// Approve/续跑的事件在返回前已全部提交 ⇒ 读到空页即尽;页上限防异常环。
func (e *clusterEngine) drainSince(ctx context.Context, sessionID string, cursor *uint64, handle func(*eventbus.Event) bool) {
	for page := 0; page < 32; page++ {
		evs, err := e.cl.Events().ListAfter(ctx, *cursor, 200)
		if err != nil {
			logger.Warn("cluster 事件排干失败", "error", err)
			return
		}
		if len(evs) == 0 {
			return
		}
		for i := range evs {
			ev := &evs[i]
			if ev.ID > *cursor {
				*cursor = ev.ID
			}
			if ev.SessionID != sessionID {
				continue
			}
			if handle(ev) {
				return
			}
		}
	}
}

// ---- 可选能力(重建/轨迹) ----

// RebuildSession 从 PG 检查点投影会话展示历史(跨副本/跨重启不 404);
// 权限档从会话授权面回读(投递时落过才有)。
func (e *clusterEngine) RebuildSession(sessionID string) ([]engine.Turn, string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, err := e.snap.Load(ctx, sessionID)
	if err != nil {
		if !errors.Is(err, checkpoint.ErrNotFound) {
			logger.Warn("cluster 会话重建:读检查点失败", "session", sessionID, "error", err)
		}
		return nil, "", false
	}
	out, ok := projectDisplayHistory(snap)
	if !ok {
		return nil, "", false
	}
	perm := ""
	if _, m, found, rerr := e.readAuthz(ctx, sessionID); rerr == nil && found {
		perm = m
	}
	return out, perm, true
}

// TraceReport 会话执行轨迹(八问)。cluster 的 Collector 由 Observer 喂,
// 启动时从 PG 事件面重放 ⇒ 轨迹跨本进程重启可重建(比单机多一层 durability)。
func (e *clusterEngine) TraceReport(sessionID string) (engine.TraceReport, bool) {
	return buildTraceReport(e.tr, sessionID)
}

// 编译期断言:cluster 形态满足内置后端的全部可选能力面。
var (
	_ engine.Engine           = (*clusterEngine)(nil)
	_ engine.CallApprover     = (*clusterEngine)(nil)
	_ engine.Confirmer        = (*clusterEngine)(nil)
	_ engine.SessionRebuilder = (*clusterEngine)(nil)
	_ engine.TraceProbe       = (*clusterEngine)(nil)
	_ engine.PolicyBinder     = (*clusterEngine)(nil)
	_ engine.MemoryBinder     = (*clusterEngine)(nil)
	_ engine.DelegatorBinder  = (*clusterEngine)(nil)
	_ engine.DelegatorProbe   = (*clusterEngine)(nil)
	_ engine.DelegateStatus   = (*clusterEngine)(nil)
)

// ---- 事件载荷辅助(PG JSON 往返后数字是 float64) ----

// clusterResult 结果事件载荷(与 cluster 包 resultPayload 同构的 wire 契约)。
type clusterResult struct {
	RunID     string   `json:"run_id"`
	Status    string   `json:"status"`
	Final     string   `json:"final"`
	Rounds    int      `json:"rounds"`
	ToolCalls int      `json:"tool_calls"`
	Uncertain []string `json:"uncertain"`
}

// decodeClusterResult 结果事件 → 结构化结果。
func decodeClusterResult(payload map[string]any) (clusterResult, error) {
	raw, _ := payload["result"].(string)
	if raw == "" {
		return clusterResult{}, errors.New("结果事件缺 result 字段")
	}
	var r clusterResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return clusterResult{}, errors.Wrap(err, "结果载荷解析失败")
	}
	return r, nil
}

// payloadString 取字符串字段(缺失/类型不符返回空串)。
func payloadString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// payloadUsage 取轮次计量(零值 = 模型没上报,不猜)。
func payloadUsage(v any) (engine.Usage, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return engine.Usage{}, false
	}
	in, inOK := payloadInt(m["prompt_tokens"])
	out, outOK := payloadInt(m["completion_tokens"])
	if !inOK && !outOK {
		return engine.Usage{}, false
	}
	return engine.Usage{InputTokens: in, OutputTokens: out}, true
}

// payloadInt 数值字段(JSON 往返后通常是 float64)。
func payloadInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// pendingFromSnapshot 从快照历史找「assistant 请求了工具但无结果」的第一个
// 调用(挂起中的那一个),返回 (调用, callID, ok)。
func pendingFromSnapshot(snap checkpoint.Snapshot) (chat.ToolCall, string, bool) {
	raw := snap.Fields["history"]
	if raw == "" {
		return chat.ToolCall{}, "", false
	}
	var msgs []chat.Message
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
		return chat.ToolCall{}, "", false
	}
	answered := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		if m.Role == chat.RoleTool && m.ToolCallID != "" {
			answered[m.ToolCallID] = true
		}
	}
	for _, m := range msgs {
		if m.Role != chat.RoleAssistant {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && !answered[tc.ID] {
				return tc, tc.ID, true
			}
		}
	}
	return chat.ToolCall{}, "", false
}
