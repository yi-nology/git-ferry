package engine

import (
	"context"
	"time"
)

// SessionCanceller 可选能力:跨副本会话取消(cluster 形态实现)。
//
// 分布式部署的实缺口:client 断开只停**本副本**的事件消费,worker 可能
// 在另一个副本继续跑(事件面是真相,跑完落库 —— 这是既有设计);缺的
// 是「显式叫停」:失控会话/用户改主意时,取消信号落共享存储,worker 在
// 安全点消费。单机形态不实现(断开即 ctx 取消,已够用)。
type SessionCanceller interface {
	// CancelSession 给会话发取消信号;幂等(重复取消无害)。信号落
	// 共享存储(PG),任何副本的 worker 都会在安全点消费。
	CancelSession(ctx context.Context, sessionID string) error
}

// TraceProbe 可选能力:会话执行轨迹报告(八问)。
//
// 数据源是 goagent-runtime trace.Collector 的**进程内存投影**:
// 重启即清零(Found=false / RunCount=0),不落库 —— 长期留存需求另议。
// 只有内置 goagent 后端实现;外部 ACP 后端无此面(不实现即不支持)。
type TraceProbe interface {
	// TraceReport 取会话轨迹;会话在本进程无执行记录返回 ok=false。
	TraceReport(sessionID string) (TraceReport, bool)
}

// TraceReport 会话执行轨迹报告 —— trace 包「八问」的序列化面:
//  1. 会话有多少次 Run            → RunCount
//  2. 哪次模型调用失败(第几轮)    → Failures[].FailedRound
//  3. 哪个 ToolCall 最慢          → SlowestToolCall
//  4. 有哪些失败的执行             → Failures
//  5. 每次 Run 的轮数/状态         → Runs
//  6. 为什么被暂停(挂起的调用)    → PausePendingCallID
//  7. 最终失败原因                 → TerminalFailure
//  8. Token 用量                   → Usage
type TraceReport struct {
	// Found 本进程是否观测过该会话的执行( false = 无记录:会话不存在或进程重启过)。
	Found bool `json:"found"`
	// RunCount 会话执行次数(含未观测到终态的开启中执行)。
	RunCount int `json:"run_count"`
	// SlowestToolCall 会话内耗时最长且已收口的工具调用(未收口不参与排名)。
	SlowestToolCall *TraceToolCall `json:"slowest_tool_call,omitempty"`
	// Failures 失败的执行清单(status=failed 的 Run)。
	Failures []TraceFailure `json:"failures"`
	// PausePendingCallID 最近一次挂起等审批的调用 ID(空 = 无挂起记录)。
	PausePendingCallID string `json:"pause_pending_call_id,omitempty"`
	// TerminalFailure 最近一次 failed 执行的错误文本(空 = 无失败记录)。
	TerminalFailure string `json:"terminal_failure,omitempty"`
	// Usage 会话 Token 聚合(全部 Run 求和;模型未上报的轮次不计)。
	Usage TraceUsage `json:"usage"`
	// Runs 执行清单(按到达序;供前端展开明细)。
	Runs []TraceRun `json:"runs"`
}

// TraceToolCall 一次工具调用的轨迹。
type TraceToolCall struct {
	CallID string `json:"call_id"`
	Tool   string `json:"tool"`
	// StartedAt/EndedAt tool_call → tool_result 到达时刻;EndedAt 零值 = 未收口。
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
	// DurationMs 已收口调用的耗时毫秒(未收口为 0)。
	DurationMs int64 `json:"duration_ms"`
	// Outcome applied / replayed / uncertain / contended / failed / approval_denied …。
	Outcome string `json:"outcome,omitempty"`
	// Bytes 结果字节数(审计轨迹面)。
	Bytes int `json:"bytes"`
}

// TraceFailure 一次失败执行的轨迹。
type TraceFailure struct {
	RunID string `json:"run_id"`
	// FailedRound 失败发生在第几轮模型调用(非失败为 0)。
	FailedRound int       `json:"failed_round"`
	Error       string    `json:"error,omitempty"`
	StartedAt   time.Time `json:"started_at"`
}

// TraceUsage Token 计数(模型未上报的轮次不计;零值是「没数据」不是「没消耗」)。
type TraceUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// TraceRun 单次执行的轨迹摘要。
type TraceRun struct {
	RunID     string    `json:"run_id"`
	Status    string    `json:"status"` // succeeded / failed / timed_out / waiting_approval / 空(未观测到状态事件)
	StartedAt time.Time `json:"started_at"`
	// EndedAt 终态/挂起事件到达时刻;零值 = 仍开启。
	EndedAt time.Time `json:"ended_at,omitempty"`
	// Error 失败原因(仅 failed 时有值)。
	Error string `json:"error,omitempty"`
	// FailedRound 失败发生的轮次(非失败为 0)。
	FailedRound int `json:"failed_round,omitempty"`
	// PendingCallID 挂起等审批的调用 ID(Status=waiting_approval 时有值)。
	PendingCallID string `json:"pending_call_id,omitempty"`
	// TurnCount 本 Run 的回合数(round_start 计数)。
	TurnCount int `json:"turn_count"`
	// Usage 本 Run 的 Token 聚合。
	Usage TraceUsage `json:"usage"`
}
