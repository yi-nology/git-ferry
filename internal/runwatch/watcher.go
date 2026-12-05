// Package runwatch 把「运行结束」转成通知/指标/心跳与失败自动补偿。
//
// 事件源两种模式：
//   - event（默认）：订阅 core 的 SubscribeRuns 完成事件，不再轮询；
//     core 在 RunTaskAsync / RunTaskWithTrigger 收尾处广播（cron/webhook/手动全覆盖）。
//   - poll：轮询最近已结束运行兜底（旧实现，可在 yaml runwatch.mode 切回），
//     首轮只建水位不发通知，避免启动把历史全喷一遍。
//
// 失败自动补偿的次数与冷却判定在 core RetryTracker（Service.AutoRetry），
// 壳层只负责「判定放行 → RunTaskAsync(auto_retry) + 通知」。
package runwatch

import (
	"strconv"

	"cmp"
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/concurrency/loop"
	"github.com/oekit/logx"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/metrics"
	"github.com/yi-nology/git-ferry/internal/notify"
)

// logger 是本包的日志出口(经 logx 门面)。
//
// **用 Delegating 而不是 Default()**:包级 var 在 init 时求值,
// 直接捕获 Default() 会永远绑在 init 那一刻的默认 logger 上,
// 消费方随后的 SetDefault 对它无效;Delegating 是**调用时**解析,
// 自动跟随 main() 里装好的后端。
var logger = logx.Delegating("runwatch")

// ModeEvent / ModePoll 事件源模式。
const (
	ModeEvent = "event"
	ModePoll  = "poll"
)

// SyncService 观察与补偿所需的最小 Service 面向接口。
type SyncService interface {
	ListTasks(ctx context.Context, repoKey string, offset, limit int) ([]*corebridge.SyncTask, int64, error)
	// ListRecentRuns 最近一批已结束 run(轻量列,跨任务)。
	// 轮询兜底一次取全窗口,替代逐任务 ListHistory 的 N+1。
	ListRecentRuns(ctx context.Context, limit int) ([]*corebridge.SyncRun, error)
	RunTaskAsync(taskKey, trigger string, webhookEventID *uint) error
	// SubscribeRuns 订阅 core 运行完成事件，返回取消函数。
	SubscribeRuns(fn func(corebridge.RunEvent)) func()
	// SubscribeReconcileDrift 订阅对账漂移事件(P3 告警闭环),返回取消函数。
	SubscribeReconcileDrift(fn func(corebridge.ReconcileDrift)) func()
	// SubscribeDrillFailures 订阅 DR 演练失败事件(core #58,告警闭环 #55)。
	SubscribeDrillFailures(fn func(corebridge.DrillFailure)) func()
	// SubscribeRPORViolations 订阅 RPO 违约事件(core #76,告警闭环)。
	SubscribeRPORViolations(fn func(corebridge.RPOViolation)) func()
	// SubscribeRunsDurable 注册具名持久消费者(#62):渠道失败进
	// event_deliveries 退避重试闭环(#55 机制激活)。
	SubscribeRunsDurable(name string, fn func(corebridge.RunEvent) error) func()
	// AutoRetry 失败自动补偿的策略计数器。
	AutoRetry() *corebridge.RetryTracker
}

// RetryConfig 失败自动补偿（转成 core AutoRetryPolicy）。
type RetryConfig struct {
	// MaxAutoRetries 同一运行失败后的自动重跑次数;0=不自动重跑
	MaxAutoRetries int `yaml:"max_auto_retries"`
	// CooldownMinutes 两次自动重跑之间的冷却
	CooldownMinutes int `yaml:"cooldown_minutes"`
}

// policy 转成 core 策略。
func (r RetryConfig) policy() corebridge.AutoRetryPolicy {
	cooldown := time.Duration(r.CooldownMinutes) * time.Minute
	if r.CooldownMinutes <= 0 {
		cooldown = 5 * time.Minute
	}
	return corebridge.AutoRetryPolicy{MaxAutoRetries: r.MaxAutoRetries, Cooldown: cooldown}
}

// Config 观察器配置。
type Config struct {
	// Mode event(默认) | poll
	Mode            string      `yaml:"mode"`
	IntervalSeconds int         `yaml:"interval_seconds"`
	HistoryLimit    int         `yaml:"history_limit"`
	Retry           RetryConfig `yaml:"retry"`
}

// Watcher 运行观察器。
type Watcher struct {
	svc      SyncService
	notifier *notify.Notifier
	hb       *notify.Heartbeat
	cfg      Config
	// notifyViaDurable event 模式下渠道通知由具名持久消费者唯一发送,
	// legacy 快速路径只做指标/心跳/自动补偿(去掉双通知入口)。
	notifyViaDurable bool

	mu   sync.Mutex
	seen map[uint]bool
	// firstPass 首轮只建水位不发通知,避免启动把历史全喷一遍（仅 poll 模式）
	firstPass bool
	// taskNames run.TaskKey -> 任务名(通知更友好)
	taskNames map[string]string
}

// New 创建观察器。
func New(svc SyncService, n *notify.Notifier, hb *notify.Heartbeat, cfg Config) *Watcher {
	if cfg.Mode == "" {
		cfg.Mode = ModeEvent
	}
	if cfg.IntervalSeconds <= 0 {
		cfg.IntervalSeconds = 30
	}
	if cfg.HistoryLimit <= 0 {
		cfg.HistoryLimit = 10
	}
	if cfg.Retry.CooldownMinutes <= 0 {
		cfg.Retry.CooldownMinutes = 5
	}
	return &Watcher{
		svc: svc, notifier: n, hb: hb, cfg: cfg,
		seen: map[uint]bool{}, firstPass: true, taskNames: map[string]string{},
	}
}

// Start 启动观察;ctx 取消即停。
func (w *Watcher) Start(ctx context.Context) {
	if w.cfg.Mode == ModeEvent {
		// 渠道通知唯一入口 = 持久消费者(失败可退避重试);legacy 订阅
		// 只保留指标/心跳/自动补偿,避免同一次运行通知两次。
		w.notifyViaDurable = true
		cancel := w.svc.SubscribeRuns(func(ev corebridge.RunEvent) {
			w.onRunEvent(ctx, &ev)
		})
		// 对账漂移告警(P3 闭环):core outbox reconcile.drift → 通知渠道。
		cancelDrift := w.svc.SubscribeReconcileDrift(func(d corebridge.ReconcileDrift) {
			w.onDriftEvent(&d)
		})
		// DR 演练失败告警(#55 闭环):core outbox dr.drill_failed → 通知渠道。
		cancelDrill := w.svc.SubscribeDrillFailures(func(f corebridge.DrillFailure) {
			w.onDrillFailure(&f)
		})
		// RPO 违约告警(#76 闭环):core outbox dr.rpo_violated → 通知渠道。
		cancelRPO := w.svc.SubscribeRPORViolations(func(v corebridge.RPOViolation) {
			w.onRPOViolation(&v)
		})
		// 通知渠道注册为具名持久消费者(#62):渠道失败进 event_deliveries
		// 退避重试闭环(#55 机制激活;legacy 订阅保留,两者受众语义独立)。
		cancelDurable := w.svc.SubscribeRunsDurable("notify:channels", func(ev corebridge.RunEvent) error {
			return w.notifier.NotifyRunSync(&notify.RunEvent{
				TaskKey:  ev.TaskKey,
				TaskName: taskNameOrEmpty(ev.Run),
				RunID:    runIDOrZero(ev.Run),
				Status:   runStatusOrEmpty(ev.Run),
				Trigger:  ev.Trigger,
				Error:    runErrorOrEmpty(ev.Run, ev.Err),
				EndAt:    ev.At,
			})
		})
		async.GoSafe(func() {
			<-ctx.Done()
			cancel()
			cancelDrift()
			cancelDrill()
			cancelRPO()
			cancelDurable()
		})
		logger.Info("run watcher started",
			"mode", ModeEvent, "max_auto_retries", w.cfg.Retry.MaxAutoRetries)
		return
	}

	// loop 契约:立即首跑(保持旧实现"首轮只建水位不发通知"的入口)、忙时丢 tick、
	// 单轮 panic 收编(循环存活)
	loop.Run(ctx, loop.Config{Interval: time.Duration(w.cfg.IntervalSeconds) * time.Second, Name: "runwatch-poll"},
		func(c context.Context) {
			w.tick(c)
		})
	logger.Info("run watcher started",
		"mode", ModePoll,
		"interval_seconds", w.cfg.IntervalSeconds,
		"max_auto_retries", w.cfg.Retry.MaxAutoRetries)
}

// onRunEvent 完成事件处理：指标 → 心跳 → 通知 → 失败自动补偿。
func (w *Watcher) onRunEvent(ctx context.Context, ev *corebridge.RunEvent) {
	run := ev.Run
	if run == nil {
		return // CreateRun 失败等，没有可播报的运行
	}
	if run.Status != "success" && run.Status != "failed" {
		return
	}
	w.emit(ctx, run)
}

// onRPOViolation RPO 违约 → 通知渠道(恒发,#76)。
func (w *Watcher) onRPOViolation(v *corebridge.RPOViolation) {
	w.notifier.NotifyDrift(&notify.DriftEvent{
		TaskKey: v.TaskKey,
		Status:  "rpo_violated",
		Message: "RPO " + v.RPOHuman + " 超过窗口 " + humanWindow(v.MaxSeconds),
		At:      v.At,
	})
}

// humanWindow 秒 → 人类可读窗口(告警正文用,不带库依赖)。
func humanWindow(sec int64) string {
	switch {
	case sec >= 86400:
		return strconv.FormatInt(sec/86400, 10) + "d"
	case sec >= 3600:
		return strconv.FormatInt(sec/3600, 10) + "h"
	case sec >= 60:
		return strconv.FormatInt(sec/60, 10) + "m"
	default:
		return strconv.FormatInt(sec, 10) + "s"
	}
}

// run 快照字段的安全取值(持久消费者重投路径 Run=nil,状态以库为准)。
func taskNameOrEmpty(r *corebridge.SyncRun) string {
	if r == nil {
		return ""
	}
	return r.TaskKey // SyncRun 无 TaskName,通知正文以 task key 呈现
}
func runIDOrZero(r *corebridge.SyncRun) uint {
	if r == nil {
		return 0
	}
	return r.ID
}
func runStatusOrEmpty(r *corebridge.SyncRun) string {
	if r == nil {
		return ""
	}
	return r.Status
}
func runErrorOrEmpty(r *corebridge.SyncRun, err error) string {
	if r != nil && r.ErrorMessage != "" {
		return r.ErrorMessage
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// onDrillFailure DR 演练失败 → 通知渠道(恒发,octopus 链路 #55)。
func (w *Watcher) onDrillFailure(f *corebridge.DrillFailure) {
	w.notifier.NotifyDrillFailure(&notify.DrillFailureEvent{
		TaskKey:    f.TaskKey,
		BundleName: f.BundleName,
		Errors:     f.Errors,
		At:         f.At,
	})
}

// onDriftEvent 对账漂移 → 通知渠道(恒发,见 NotifyDrift)。
func (w *Watcher) onDriftEvent(d *corebridge.ReconcileDrift) {
	w.notifier.NotifyDrift(&notify.DriftEvent{
		TaskKey:     d.TaskKey,
		Status:      d.Status,
		Message:     d.Message,
		SourceAhead: d.SourceAhead,
		TargetAhead: d.TargetAhead,
		At:          d.At,
	})
}

// emit 播报一次已完成的运行（事件/轮询两条路径共用）。
func (w *Watcher) emit(ctx context.Context, run *corebridge.SyncRun) {
	metrics.ObserveSyncRunWithTask(run.TaskKey, run.Status)
	failed := run.Status == "failed"
	if w.hb != nil {
		w.hb.MarkResult(failed)
	}
	endAt := time.Now()
	if run.EndTime != nil {
		endAt = *run.EndTime
	}
	if !w.notifyViaDurable {
		w.notifier.NotifyRun(&notify.RunEvent{
			TaskKey:   run.TaskKey,
			TaskName:  w.taskName(ctx, run.TaskKey),
			RunID:     run.ID,
			Status:    run.Status,
			Trigger:   run.TriggerSource,
			Error:     run.ErrorMessage,
			ErrorType: run.ErrorType,
			Duration:  time.Duration(run.DurationMs) * time.Millisecond,
			EndAt:     endAt,
		})
	}

	if failed {
		w.maybeAutoRetry(ctx, run)
	}
}

// taskName 任务名（事件模式下按需查一次并缓存；轮询模式在扫描时已填充）。
func (w *Watcher) taskName(ctx context.Context, key string) string {
	w.mu.Lock()
	name := w.taskNames[key]
	w.mu.Unlock()
	if name != "" {
		return name
	}
	// 可选能力：实现方（真实 Service）可查单个任务；测试桩可不实现
	getter, ok := w.svc.(taskGetter)
	if !ok {
		return ""
	}
	if task, err := getter.GetTask(ctx, key); err == nil && task != nil && task.Name != "" {
		w.mu.Lock()
		w.taskNames[key] = task.Name
		w.mu.Unlock()
		return task.Name
	}
	return ""
}

// taskGetter 可选能力：查单个任务（轮询模式的 fake 可不实现）。
type taskGetter interface {
	GetTask(ctx context.Context, key string) (*corebridge.SyncTask, error)
}

// maybeAutoRetry 询问 core 策略，放行则触发一次 auto_retry。
func (w *Watcher) maybeAutoRetry(ctx context.Context, run *corebridge.SyncRun) {
	d := w.svc.AutoRetry().ShouldRetry(run, w.cfg.Retry.policy())
	if !d.Retry {
		return
	}
	logger.Info("auto retry failed sync run",
		"run_id", run.ID, "task", run.TaskKey, "attempt", d.Attempt)
	if err := w.svc.RunTaskAsync(run.TaskKey, corebridge.TriggerAutoRetry, nil); err != nil {
		logger.Warn("auto retry failed", "run_id", run.ID, "error", err, "reason", d.Reason)
	}
}

// Tick 导出供测试:扫描一轮（仅 poll 模式使用）。
func (w *Watcher) Tick(ctx context.Context) { w.tick(ctx) }

func (w *Watcher) tick(ctx context.Context) {
	runs, err := w.collectRecent(ctx)
	if err != nil {
		logger.Warn("run watch collect failed", "error", err)
		return
	}
	w.pruneMaps(runs)
	sortRunsByID(runs)

	w.mu.Lock()
	first := w.firstPass
	w.firstPass = false
	w.mu.Unlock()

	for _, run := range runs {
		if run.Status != "success" && run.Status != "failed" {
			continue
		}
		w.mu.Lock()
		already := w.seen[run.ID]
		if !already {
			w.seen[run.ID] = true
		}
		w.mu.Unlock()

		if first || already {
			continue // 首轮只建水位;已见过跳过
		}
		w.emit(ctx, run)
	}
}

// collectRecent 拉取本轮观察窗口:任务名清单 + 一次跨任务最近运行查询。
//
// 以前是「每个任务调一次 ListHistory」——500 个任务就是 500 条查询/轮,
// 且每次带 COUNT 与 Steps 关联;现在任务列表只用于补任务名,运行数据一次取回。
func (w *Watcher) collectRecent(ctx context.Context) ([]*corebridge.SyncRun, error) {
	const pageSize = 50
	taskCount := 0
	offset := 0
	for {
		tasks, total, err := w.svc.ListTasks(ctx, "", offset, pageSize)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			if t.Name != "" {
				w.mu.Lock()
				w.taskNames[t.Key] = t.Name
				w.mu.Unlock()
			}
		}
		taskCount += len(tasks)
		offset += len(tasks)
		if len(tasks) == 0 || int64(offset) >= total {
			break
		}
	}
	// 窗口按「每任务 HistoryLimit 条」估算,并收敛到 [200, 2000];
	// 轮询间隔内新增的运行量远小于该窗口,不会漏事件。
	limit := taskCount * w.cfg.HistoryLimit
	if limit < 200 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	return w.svc.ListRecentRuns(ctx, limit)
}

// pruneMaps 防止 seen/taskNames 随 run ID 无限增长。
// 只保留「本轮扫描到的 ID + 最近 1000 个」,旧 ID 丢弃。
// run ID 单调递增,过期条目不会再被查询命中。
func (w *Watcher) pruneMaps(current []*corebridge.SyncRun) {
	const maxKeep = 1000
	live := make(map[uint]bool, len(current))
	for _, r := range current {
		live[r.ID] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.seen) <= maxKeep {
		return
	}
	for id := range w.seen {
		if !live[id] {
			delete(w.seen, id)
		}
	}
	// 超限时再砍:按 ID 升序删最老的
	if len(w.seen) > maxKeep {
		ids := make([]uint, 0, len(w.seen))
		for id := range w.seen {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids[:len(ids)-maxKeep] {
			delete(w.seen, id)
		}
	}
}

// sortRunsByID 按 run ID 升序排。用标准库 slices.SortFunc(O(n log n)),
// 替代原先手写的插入排序(O(n²))。
func sortRunsByID(runs []*corebridge.SyncRun) {
	slices.SortFunc(runs, func(a, b *corebridge.SyncRun) int {
		return cmp.Compare(a.ID, b.ID)
	})
}
