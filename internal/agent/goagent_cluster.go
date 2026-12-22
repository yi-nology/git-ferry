// goagent_cluster.go 内置后端的 cluster 形态:执行面在 goagent-runtime
// cluster(PG 多副本 worker 池,任务板认领 + 租约 + 事件面协调),本副本
// 只做投递、事件映射与确认续跑。与单机形态(goagent_engine.go)的差异
// 全部有据:
//
//   - 流式 delta:经 v0.10.0 的 Config.DeltaSink 缝——执行副本收到逐片
//     增量直写自有流表(ai_stream_deltas),SSE 侧与事件面同 tick 轮询读
//     (跨副本通道 = PG,由宿主选,runtime 不绑定);
//   - 事件面真相在 PG:Run/Approve 直接轮询 Events().ListAfter(投递前
//     基线游标)映射 SSE,顺序确定(结果事件 ID 最大);Observer 只喂
//     trace 投影(启动时从事件面重放,轨迹跨重启可重建);
//   - 审批闸跑在 worker(无请求 ctx):角色/权限档经 v0.10.0 的
//     TaskIdentity→Task.Tenant→GateIdentity 缝随任务携带,执行前注入 ctx,
//     闸与工具读到与单机同源的身份面(没带身份 = 拒绝,fail-closed);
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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/concurrency/syncx"
	"github.com/oekit/pkg/convert"
	"github.com/oekit/pkg/ctxscope"
	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/stringx"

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
	// signals 会话控制信号面(跨副本取消):宿主生产(CancelSession),
	// worker 经 cluster.Config.Control 在安全点消费。
	signals *pgSignals
	model   *goagentModel
	budget  roundguard.Budget
	// memManifest 记忆摘要。⚠️ cluster 的 System 在 Start 时定格,
	// SetMemory 热更新对 worker 不生效(重启生效),见 SetMemory 注释。
	memManifest string
	modelName   string
	// locks 每会话串行闸(KeyedGate,容量 1):同会话并发在本副本内排队
	// (跨副本由任务板+序号闸裁决)。档位随会话回收经 ResetTrace → Delete
	// 释放(旧手写 map 只增不减,长驻进程慢性泄漏)。
	locks *syncx.KeyedGate
	tr    *trace.Collector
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
		signals:     &pgSignals{pool: pool},
		model:       newGoagentModel(cm, infos),
		budget:      roundguard.Budget{MaxRounds: defaultMaxRounds},
		memManifest: cfg.MemoryManifest,
		modelName:   cfg.Model,
		locks:       syncx.NewKeyedGate(1),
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
		// worker 路径被吞掉的失败(runtime#127):PG 抖动导致集群空转、
		// 任务跨副本无限重试时,从日志可诊断;runtime 已按同会话同阶段
		// 30s 节流,不会刷屏。
		OnWorkerError: func(err error, phase string) {
			logger.Warn("cluster worker 失败", "phase", phase, "error", err)
		},
		// v0.10.0 三缝(#61/#63):增量交宿主通道;身份随任务携带并在
		// 执行前恢复进 ctx(闸/工具与单机同源读取)。
		DeltaSink:    e.publishDelta,
		TaskIdentity: encodeClusterIdentity,
		GateIdentity: decodeClusterIdentity,
		// 会话控制面:跨副本取消(ai_session_signals)。worker 在安全点
		// 消费 pause/cancel(runtime worker.go 已有消费面);steer/queue
		// 词表也一并支持,宿主暂只生产 cancel。
		Control: e.signals,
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

// ensureClusterTables 本副本自有表(幂等):流式增量面 + 挂起期消息暂存。
// cluster 参考表由 cluster.New 的 pgstore.EnsureSchema 负责,不重复建。
// (身份面不再用表——v0.10.0 起随 Task.Tenant 携带,见 encodeClusterIdentity。)
func ensureClusterTables(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, "开启建表事务失败")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// 多副本并发冷启动时 IF NOT EXISTS 挡不住「正在建」:PostgreSQL 并发
	// DDL 会撞 pg_type 唯一索引冲突 23505(runtime v0.18.0 kind 实测同形
	// 缺陷)⇒ schema 级咨询锁串行化。锁键固定且与 cluster.New 的
	// EnsureSchema 不同键,两处互不等待。
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('git-ferry:agent:ensure-cluster-tables'))`); err != nil {
		return errors.Wrap(err, "获取建表咨询锁失败")
	}
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS ai_session_parked (
			session_id TEXT PRIMARY KEY,
			message    TEXT NOT NULL,
			updated_at BIGINT NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS ai_stream_deltas (
			seq        BIGSERIAL PRIMARY KEY,
			session_id TEXT NOT NULL,
			payload    TEXT NOT NULL,
			created_at BIGINT NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS ai_stream_deltas_session
		 ON ai_stream_deltas (session_id, seq)`,
		`CREATE TABLE IF NOT EXISTS ai_session_signals (
			id         BIGSERIAL PRIMARY KEY,
			sig_id     TEXT NOT NULL,
			session_id TEXT NOT NULL,
			kind       TEXT NOT NULL,
			consumed_at BIGINT NOT NULL DEFAULT 0,
			created_at BIGINT NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS ai_session_signals_pending
		 ON ai_session_signals (session_id) WHERE consumed_at = 0`,
	} {
		if _, err := tx.Exec(ctx, ddl); err != nil {
			return errors.Wrap(err, "初始化 cluster 自有表失败")
		}
	}
	return tx.Commit(ctx)
}

// ID 后端标识:与单机同名(它就是内置后端的集群形态,不是另一种后端)。
func (e *clusterEngine) ID() string { return "internal" }

// ResetTrace 会话被回收时丢弃轨迹投影(runtime trace.Collector.Reset)。
func (e *clusterEngine) ResetTrace(sessionID string) {
	e.tr.Reset(sessionID)
	// 顺带回收会话串行闸档位(空闲才删;同会话再次 Run 按首次使用重建)。
	_ = e.locks.Delete(sessionID)
}

// CancelSession 跨副本取消(engine.SessionCanceller):取消信号落 PG,
// 任何副本的 worker 都会在安全点(runtime worker.go cancelledSession)
// 消费并把任务收场 —— 失控会话不再只能等它自己跑完。
// 幂等:重复取消产生多条信号,worker 消费一次即收场,余量被 Ack 清掉。
func (e *clusterEngine) CancelSession(ctx context.Context, sessionID string) error {
	if err := e.signals.Emit(ctx, sessionID, agentloop.SignalCancel); err != nil {
		return err
	}
	logger.Info("会话取消信号已落库", "session", sessionID)
	return nil
}

// ToolsRegistry 与对话同一份工具注册表(MCP 端点共享,策略/委派任务板单源)。
func (e *clusterEngine) ToolsRegistry() *tools.Registry { return e.reg }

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

// ---- 会话控制信号(PG,跨副本可见;agentloop.Control 的宿主实现) ----

// pgSignals 会话控制信号存储:显式取消(失控会话叫停)走这里落库,
// worker 经 cluster.Config.Control 在安全点消费(runtime worker.go
// cancelledSession/pausedSession 已有消费面,宿主只补「信号生产 + 存储」)。
// 信号幂等:sig_id 唯一,重复 Ack 无害;Poll 只吐未消费的。
type pgSignals struct {
	pool *pgxpool.Pool
}

var _ agentloop.Control = (*pgSignals)(nil)

// Emit 落一条控制信号。kind = agentloop.SignalType(pause|cancel|steer|queue)。
func (p *pgSignals) Emit(ctx context.Context, sessionID string, kind agentloop.SignalType) error {
	if sessionID == "" {
		return errors.New("cluster 控制信号会话 ID 为空")
	}
	// sig_id 只要会话内唯一即可:crypto/rand 失败(近乎不可能)退化为
	// 单调纳秒时间戳,幂等语义不受影响。
	sigID, err := stringx.RandomToken(16, stringx.TokenHex)
	if err != nil {
		sigID = fmt.Sprintf("sig-%d", time.Now().UnixNano())
	}
	if _, err := p.pool.Exec(ctx,
		`INSERT INTO ai_session_signals (sig_id, session_id, kind, created_at)
		 VALUES ($1, $2, $3, extract(epoch from now())::bigint)`,
		sigID, sessionID, string(kind)); err != nil {
		return errors.Wrap(err, "落控制信号失败", "session", sessionID, "kind", kind)
	}
	return nil
}

// Poll 读未消费信号(agentloop.Control;worker 安全点调用)。
// id 即会话 ID(cluster Submit 把 TaskID 钉成 sessionID)。
func (p *pgSignals) Poll(ctx context.Context, sessionID string) ([]agentloop.Signal, error) {
	rows, err := p.pool.Query(ctx,
		`SELECT sig_id, kind FROM ai_session_signals
		 WHERE session_id = $1 AND consumed_at = 0 ORDER BY id`, sessionID)
	if err != nil {
		return nil, errors.Wrap(err, "读控制信号失败", "session", sessionID)
	}
	defer rows.Close()
	var out []agentloop.Signal
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, errors.Wrap(err, "扫控制信号失败", "session", sessionID)
		}
		out = append(out, agentloop.Signal{ID: id, Type: agentloop.SignalType(kind)})
	}
	return out, rows.Err()
}

// Ack 标记信号已消费(进入 checkpoint 后调用;重复 Ack 幂等)。
func (p *pgSignals) Ack(ctx context.Context, sessionID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := p.pool.Exec(ctx,
		`UPDATE ai_session_signals SET consumed_at = extract(epoch from now())::bigint
		 WHERE session_id = $1 AND sig_id = ANY($2) AND consumed_at = 0`,
		sessionID, ids)
	if err != nil {
		return errors.Wrap(err, "确认控制信号失败", "session", sessionID)
	}
	return nil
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

// ---- 会话身份(随任务携带:v0.10.0 TaskIdentity→Tenant→GateIdentity) ----

// clusterIdentity 任务携带的会话身份(Tenant 载荷;开放键,宿主编解码)。
type clusterIdentity struct {
	Role     string `json:"role"`
	PermMode string `json:"perm_mode"`
}

// identityKey Run 把本轮身份放进 ctx,供 Submit 内的 TaskIdentity 读取
// (TaskIdentity 是 Config 级闭包,拿不到本次 sess——经 ctx 传递)。
var identityKey = ctxscope.NewKey[clusterIdentity]("git-ferry/agent.clusterIdentity")

// encodeClusterIdentity TaskIdentity 缝:把 ctx 里的会话身份编进 Task.Tenant。
func encodeClusterIdentity(ctx context.Context, _, _ string) string {
	id, ok := ctxscope.From(ctx, identityKey)
	if !ok {
		return ""
	}
	b, err := json.Marshal(id)
	if err != nil {
		logger.Warn("cluster 身份载荷编码失败", "error", err)
		return ""
	}
	return string(b)
}

// decodeClusterIdentity GateIdentity 缝:执行前把 Tenant 恢复进 ctx
// (角色 + 权限档 scope),闸与工具与单机同源读取。
// Role 为空(没带身份的请求)⇒ 不注入 ⇒ 闸 fail-closed 拒绝。
func decodeClusterIdentity(ctx context.Context, task taskboard.Task) context.Context { //nolint:gocritic // 上游 GateIdentity 契约按值传 Task
	if task.Tenant == "" {
		return ctx
	}
	var id clusterIdentity
	if err := json.Unmarshal([]byte(task.Tenant), &id); err != nil {
		logger.Warn("cluster 身份载荷解析失败", "task", string(task.ID), "error", err)
		return ctx
	}
	if id.Role != "" {
		// 损坏/伪造的角色字符串在 CanWrite 的矩阵查询里自然落到 deny。
		ctx = authz.WithRole(ctx, authz.Role(id.Role))
	}
	if id.PermMode != "" {
		ctx = tools.WithScope(ctx, permScope{mode: id.PermMode})
	}
	return ctx
}

// permScope 只带权限档的最小 SessionScope:GateIdentity 注入的档位经它
// 喂给 PolicyVerdict。其余能力在 worker 侧本就不存在(确认链路只在本
// 副本执行)——如实返回存不住/空,不假装成功。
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
// 完全同源(角色 → 策略档 → suspend),身份来源:
//   - worker 侧:GateIdentity 已把 Task.Tenant 恢复进 ctx(角色 + 权限档
//     scope);确认续跑面本来就有请求 ctx——两条路径闸代码零分叉;
//   - ctx 没带身份(Tenant 空/编码缺失)= 不可证明获准 ⇒ 拒绝(fail-closed)。
//
// ★ 用 RoleFromContextOk 而不是 RoleFromContext:后者缺省回落 readonly
// (安全侧兜底),分不清「真没带身份」与「显式 readonly」——前者要拒绝,
// 后者本来就该拒绝,但语义必须可辨(注入面按「有没有身份」决策)。
func (e *clusterEngine) approvalGate(ctx context.Context, sessionID string, call chat.ToolCall) (agentloop.Approval, error) {
	role, hasRole := authz.RoleFromContextOk(ctx)
	if !hasRole {
		return agentloop.ApprovalDeny, nil
	}
	if !authz.CanWrite(role) {
		return agentloop.ApprovalDeny, nil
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
	// 挂起期消息暂存:进 Run 前会话已挂起 ⇒ 本消息未入历史,不存会丢。
	// **本地短路重发确认卡**(不投递任务):runtime v0.21 起认领闸对等审批
	// 会话不认领(worker.go「挂起等审批的会话不认领」,防空转风暴),投了
	// 也无人执行,消费端只会干等到超时 —— 短路职责由宿主承担:模型不再
	// 被调,确认卡从快照重发,与既有「挂起短路」语义逐字一致。
	if lerr == nil && snap.Status == agentloop.StatusAwaitingApproval && in.Message != "" {
		if perr := e.parked.Park(ctx, sessionID, in.Message); perr != nil {
			logger.Warn("挂起期消息暂存失败", "error", perr, "session", sessionID)
		}
		ev := engine.Event{Type: engine.EventToolConfirm}
		if call, callID, ok := pendingFromSnapshot(&snap); ok {
			ev.Token = callID
			ev.Tool = call.Name
			ev.Args = strutil.Truncate(call.Arguments, 300)
		} else {
			// 快照读不到挂起调用(PG 抖动/已被清):卡照发,Token 空由前端
			// 当错误呈现 —— 比静默不发可诊断。
			logger.Warn("cluster 挂起确认卡缺 callID", "session", sessionID)
		}
		emit(ev)
		emit(engine.Event{Type: engine.EventDone})
		close(out)
		cancel()
		return out, cancel, nil
	}
	// 本轮身份放进 ctx:TaskIdentity(Config 级闭包)在 Submit 内读它,
	// 编码进 Task.Tenant 随任务跨副本;没带角色的请求编码为空 Role,
	// 执行侧不注入 ⇒ 闸 fail-closed 拒绝。
	id := clusterIdentity{PermMode: sess.PermissionMode()}
	if role, ok := authz.RoleFromContextOk(ctx); ok {
		id.Role = string(role)
	}
	ctx = ctxscope.With(ctx, identityKey, id)
	// 流表清残留(上一轮漏读/崩溃遗留);顺带清 1 天前的全局残留。
	e.purgeStream(ctx, sessionID)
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

// consumeRun 轮询事件面 + 流表直到结果事件(或超时/取消),逐条映射 SSE。
// 顺序:每 tick 先排干流表增量、再读事件面——结果事件是本轮最后落库的
// (worker 同步:增量写完才 Finish),先增量后事件保证 done 前 delta 不丢。
func (e *clusterEngine) consumeRun(ctx context.Context, sess engine.Session, since uint64, emit func(engine.Event)) {
	sessionID := sess.SessionID()
	cursor := since
	var deltaCursor int64
	deadline := time.Now().Add(clusterRunTimeout)
	st := &clusterRunState{}
	pollTimer := time.NewTimer(clusterPollInterval)
	defer pollTimer.Stop()
	for {
		if ctx.Err() != nil {
			// 消费方断开:静默收敛(事件面是真相,快照已持久化)。
			return
		}
		if time.Now().After(deadline) {
			emit(engine.Event{Type: engine.EventError, Content: "集群执行超时(等待结果超过 10 分钟)"})
			return
		}
		if derr := e.drainDeltas(ctx, sessionID, &deltaCursor, emit); derr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(derr)})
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
		case <-pollTimer.C:
			pollTimer.Reset(clusterPollInterval)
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
			// 不补发 delta:终答文本已作为**流式片**经流表(DeltaSink 通道)
			// 到前端,再发 Final 会重复(实测文本×2);此处只收尾。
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
			if call, callID, ok := pendingFromSnapshot(&snap); ok {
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
		// 超时:流式片可能只到半截(模型被掐),但补发 Final 同样会与
		// 已到的片重复——收尾即可,文本面以已到片为准。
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
		// 每会话串行:与本副本的 Run 排队(跨副本由任务板+序号闸裁决;
		// KeyedGate 档位随会话回收经 ResetTrace → Delete 释放)。
		release, aerr := e.locks.Acquire(ctx, sessionID)
		if aerr != nil {
			return
		}
		defer release()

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
			// 续跑的流式增量同样走宿主通道(#61)——漏接则 approve 面
			// 仍是 Joint+无 Bus 丢片,前端只见 done 不见文本(实测踩过)。
			DeltaSink: e.publishDelta,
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
		var deltaCursor int64
		e.purgeStream(ctx, sessionID)
		res, aerr := loop.Approve(actx, sessionID, callID, true)
		// Approve 返回前事件已随 Joint 提交 ⇒ 同步排干(工具卡/状态事件);
		// 模型流此时已结束,增量全部落库 ⇒ 流表一并排干到空。
		e.drainSince(ctx, sessionID, &since, func(ev *eventbus.Event) bool {
			return e.mapClusterEvent(ctx, sess, ev, st, emit)
		})
		if derr := e.drainDeltas(ctx, sessionID, &deltaCursor, emit); derr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(derr)})
			return
		}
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
		if derr := e.drainDeltas(ctx, sessionID, &deltaCursor, emit); derr != nil {
			emit(engine.Event{Type: engine.EventError, Content: errText(derr)})
			return
		}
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

// publishDelta DeltaSink 缝(#61):执行副本收到逐片增量,直写自有流表。
// 只收文本片(前端 delta 词表);租约 ctx 可能已取消,写库用 WithoutCancel;
// 观测面尽力而为——失败记日志不打断模型流。
func (e *clusterEngine) publishDelta(ctx context.Context, sessionID string, payload map[string]any) {
	if kind, _ := payload["kind"].(string); kind != "text" {
		return
	}
	text, _ := payload["text"].(string)
	if text == "" {
		return
	}
	if _, err := e.pool.Exec(context.WithoutCancel(ctx),
		`INSERT INTO ai_stream_deltas (session_id, payload, created_at)
		 VALUES ($1, $2, extract(epoch from now())::bigint)`,
		sessionID, text); err != nil {
		logger.Warn("cluster 流式增量落库失败", "error", err, "session", sessionID)
	}
}

// purgeStream 清本会话的流表残留(上一轮漏读/崩溃遗留)与 1 天前的全局
// 残留(死会话不会再有 Run)。同会话串行前提下清旧行安全。
func (e *clusterEngine) purgeStream(ctx context.Context, sessionID string) {
	if _, err := e.pool.Exec(ctx,
		`DELETE FROM ai_stream_deltas WHERE session_id = $1`, sessionID); err != nil {
		logger.Warn("cluster 流表清理失败", "error", err, "session", sessionID)
	}
	if _, err := e.pool.Exec(ctx,
		`DELETE FROM ai_stream_deltas WHERE created_at < extract(epoch from now())::bigint - 86400`); err != nil {
		logger.Warn("cluster 流表过期清理失败", "error", err)
	}
}

// drainDeltas 把本会话流表里游标之后的增量同步排干(读到空页即尽;
// 页上限防异常环)。cursor 单调推进,重复调用不重发。
func (e *clusterEngine) drainDeltas(ctx context.Context, sessionID string, cursor *int64, emit func(engine.Event)) error {
	for page := 0; page < 64; page++ {
		rows, err := e.pool.Query(ctx,
			`SELECT seq, payload FROM ai_stream_deltas
			 WHERE session_id = $1 AND seq > $2 ORDER BY seq LIMIT 200`,
			sessionID, *cursor)
		if err != nil {
			return errors.Wrap(err, "读流式增量失败", "session", sessionID)
		}
		n := 0
		for rows.Next() {
			var seq int64
			var text string
			if err := rows.Scan(&seq, &text); err != nil {
				rows.Close()
				return errors.Wrap(err, "扫描流式增量失败")
			}
			if seq > *cursor {
				*cursor = seq
			}
			n++
			emit(engine.Event{Type: engine.EventDelta, Content: text})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.Wrap(err, "遍历流式增量失败")
		}
		rows.Close()
		if n == 0 {
			return nil
		}
	}
	return nil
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
	out, ok := projectDisplayHistory(&snap)
	if !ok {
		return nil, "", false
	}
	// 权限档不持久化(与单机同口径:重启回默认);身份面走任务携带
	// (TaskIdentity),只覆盖执行期不覆盖展示期。
	return out, "", true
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

// payloadString 取字符串字段(缺失/类型不符返回空串;形态收敛单源委托
// oekit/pkg/convert,不在此另写断言)。
func payloadString(m map[string]any, key string) string {
	s, _ := convert.MapGetString(m, key)
	return s
}

// payloadUsage 取轮次计量(零值 = 模型没上报,不猜)。
func payloadUsage(v any) (engine.Usage, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return engine.Usage{}, false
	}
	in, inOK := convert.MapGetInt(m, "prompt_tokens")
	out, outOK := convert.MapGetInt(m, "completion_tokens")
	if !inOK && !outOK {
		return engine.Usage{}, false
	}
	return engine.Usage{InputTokens: in, OutputTokens: out}, true
}

// pendingFromSnapshot 从快照历史找「assistant 请求了工具但无结果」的第一个
// 调用(挂起中的那一个),返回 (调用, callID, ok)。
func pendingFromSnapshot(snap *checkpoint.Snapshot) (chat.ToolCall, string, bool) {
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
