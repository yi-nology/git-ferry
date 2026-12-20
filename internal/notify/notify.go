package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/oekit/pkg/errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
)

// logger 是本包的日志出口(经 logx 门面)。
//
// **用 Delegating 而不是 Default()**:包级 var 在 init 时求值,
// 直接捕获 Default() 会永远绑在 init 那一刻的默认 logger 上,
// 消费方随后的 SetDefault 对它无效;Delegating 是**调用时**解析,
// 自动跟随 main() 里装好的后端。
var logger = logx.Delegating("notify")

// notifyChannelTimeout 单个通知渠道的发送上限(渠道之间互不占用预算)。
const notifyChannelTimeout = 8 * time.Second

// RunEvent 一次同步运行的结束事件。
type RunEvent struct {
	TaskKey   string
	TaskName  string
	RunID     uint
	Status    string // success | failed
	Trigger   string
	Error     string
	ErrorType string
	Duration  time.Duration
	EndAt     time.Time
}

// Notifier 多通道通知器。
type Notifier struct {
	cfg    *Config
	client *http.Client
	// wg/pending 在途异步发送的 join 面:停机时 Close(ctx) 有界等待,
	// drift/drill 这类恒发告警不再被进程退出杀掉最后一批。
	// pending 是超时留痕用的近似计数(与 wg 同增同减)。
	wg      sync.WaitGroup
	pending atomic.Int32
}

// New 创建通知器;cfg 为空时返回可安全调用的空实现。
func New(cfg *Config) *Notifier {
	if cfg == nil {
		cfg = &Config{}
	}
	return &Notifier{
		cfg: cfg,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// NotifyRun 异步派发运行结束通知(不阻塞调用方)。
// 发送进 wg 跟踪:停机时 Close 有界等待,不再静默丢最后一批。
func (n *Notifier) NotifyRun(ev *RunEvent) {
	if n == nil || ev == nil || !n.cfg.Enabled() {
		return
	}
	if n.cfg.OnlyFail && ev.Status == "success" {
		return
	}
	n.track()
	async.GoSafe(func() {
		defer n.untrack()
		// 每个渠道各自限时(见 send*),不再共用一个总超时 ——
		// 否则前一个渠道慢就把后面渠道的预算吃光。
		n.pushAll(context.Background(), ev)
	})
}

// NotifyRunSync 同步形态(#62):返回是否全部渠道投递成功——具名持久
// 消费者(SubscribeRunsDurable)的回调契约要求 error,失败进
// event_deliveries 退避重试闭环(#55 机制激活;此前壳层零注册,闭环休眠)。
// 幂等契约:at-least-once 下渠道可能收到重复通知(与 drift/drill 告警同)。
// Enabled=false 或命中 OnlyFail 过滤时返回 nil(视为「无需投递」,不耗预算)。
func (n *Notifier) NotifyRunSync(ev *RunEvent) error {
	if n == nil || ev == nil || !n.cfg.Enabled() {
		return nil
	}
	if n.cfg.OnlyFail && ev.Status == "success" {
		return nil
	}
	var errs []error
	// 与 pushAll 同渠道集;逐渠道独立成败,聚合首个错误供 last_error 落库。
	// 每渠道传独立 ctx(send* 内部各自限时 8s):旧实现共享一个 4×渠道超时
	// 的父 ctx,渠道 >4 个时后面渠道拿到的派生 ctx 已过期,错误以
	// deadline exceeded 落 last_error(重试噪声),「渠道之间互不占预算」
	// 的声明被父 ctx 打破。
	for i := range n.cfg.Ntfy {
		if err := n.sendNtfy(context.Background(), &n.cfg.Ntfy[i], ev); err != nil {
			logger.Warn("notify ntfy (durable) failed", "error", redactError(err), "url", redactSecretURL(n.cfg.Ntfy[i].URL))
			errs = append(errs, err)
		}
	}
	for i := range n.cfg.Gotify {
		if err := n.sendGotify(context.Background(), &n.cfg.Gotify[i], ev); err != nil {
			logger.Warn("notify gotify (durable) failed", "error", redactError(err), "url", redactSecretURL(n.cfg.Gotify[i].URL))
			errs = append(errs, err)
		}
	}
	if n.cfg.Webhook != nil {
		if err := n.sendWebhook(context.Background(), n.cfg.Webhook, ev); err != nil {
			logger.Warn("notify webhook (durable) failed", "error", redactError(err))
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// DriftEvent 对账漂移告警(低频、恒发——不走 Events 生命周期过滤)。
type DriftEvent struct {
	TaskKey     string
	Status      string // drift/source_missing/target_missing
	Message     string
	SourceAhead int
	TargetAhead int
	At          time.Time
}

// DrillFailureEvent DR 演练失败告警(core outbox dr.drill_failed,#58/#55)。
type DrillFailureEvent struct {
	TaskKey    string
	BundleName string
	Errors     []string
	At         time.Time
}

// NotifyDrillFailure 异步派发演练失败告警。
// 与 NotifyDrift 同纪律:低频运维告警**恒发**(不走 Events 生命周期过滤)。
func (n *Notifier) NotifyDrillFailure(ev *DrillFailureEvent) {
	if n == nil || ev == nil || !n.cfg.Enabled() {
		return
	}
	status := "drill_failed"
	if ev.TaskKey == "" {
		status = "drill_failed:global"
	}
	runEv := &RunEvent{
		TaskKey: ev.TaskKey,
		Status:  status,
		Trigger: "dr-drill",
		Error:   fmt.Sprintf("DR 演练失败 [%s]: %s", ev.BundleName, strings.Join(ev.Errors, "; ")),
		EndAt:   ev.At,
	}
	if runEv.EndAt.IsZero() {
		runEv.EndAt = time.Now()
	}
	n.track()
	async.GoSafe(func() {
		defer n.untrack()
		n.pushDriftAll(context.Background(), runEv)
	})
}

// NotifyDrift 异步派发对账漂移告警。
//
// 与 NotifyRun 的差异:**恒发**(不按 cfg.Events 过滤)——漂移是低频
// 运维告警,用户配置 success/failed 生命周期过滤不应把它静默掉;
// 渠道级 Enabled 仍是总开关。
func (n *Notifier) NotifyDrift(ev *DriftEvent) {
	if n == nil || ev == nil || !n.cfg.Enabled() {
		return
	}
	// 映射成 RunEvent 走既有 send* 通道(消息格式复用,Status=drift)。
	runEv := &RunEvent{
		TaskKey: ev.TaskKey,
		Status:  "drift",
		Trigger: "reconcile",
		Error:   fmt.Sprintf("[%s] %s (source ahead=%d, target ahead=%d)", ev.Status, ev.Message, ev.SourceAhead, ev.TargetAhead),
		EndAt:   ev.At,
	}
	if runEv.EndAt.IsZero() {
		runEv.EndAt = time.Now()
	}
	n.track()
	async.GoSafe(func() {
		defer n.untrack()
		n.pushDriftAll(context.Background(), runEv)
	})
}

// track/untrack 在途发送计数:wg 供 Close 阻塞等待,pending 供超时留痕。
func (n *Notifier) track() {
	n.pending.Add(1)
	n.wg.Add(1)
}

func (n *Notifier) untrack() {
	n.pending.Add(-1)
	n.wg.Done()
}

// Close 排空在途异步通知,停机不再丢最后一批(drift/drill 告警)。
// ctx 限时:到期返回仍未完成的数量(供停机日志留痕);在途单条发送
// 由渠道各自的 8s 超时兜底,不会无限挂。可重复调用;nil 安全。
func (n *Notifier) Close(ctx context.Context) int {
	if n == nil {
		return 0
	}
	done := make(chan struct{})
	async.GoSafe(func() {
		n.wg.Wait()
		close(done)
	})
	select {
	case <-done:
		return 0
	case <-ctx.Done():
		return int(n.pending.Load())
	}
}

// pushDriftAll 漂移专用推送:与 pushAll 同渠道,但不做 wantEvent 过滤。
func (n *Notifier) pushDriftAll(ctx context.Context, ev *RunEvent) {
	for i := range n.cfg.Ntfy {
		cfg := &n.cfg.Ntfy[i]
		if err := n.sendNtfy(ctx, cfg, ev); err != nil {
			logger.Warn("notify ntfy drift failed", "error", redactError(err), "url", redactSecretURL(cfg.URL))
		}
	}
	for i := range n.cfg.Gotify {
		cfg := &n.cfg.Gotify[i]
		if err := n.sendGotify(ctx, cfg, ev); err != nil {
			logger.Warn("notify gotify drift failed", "error", redactError(err), "url", redactSecretURL(cfg.URL))
		}
	}
	if n.cfg.Webhook != nil {
		if err := n.sendWebhook(ctx, n.cfg.Webhook, ev); err != nil {
			logger.Warn("notify webhook drift failed", "error", redactError(err), "url", redactSecretURL(n.cfg.Webhook.FailURL))
		}
	}
}

func (n *Notifier) pushAll(ctx context.Context, ev *RunEvent) {
	for i := range n.cfg.Ntfy {
		cfg := &n.cfg.Ntfy[i]
		if !wantEvent(cfg.Events, ev.Status) {
			continue
		}
		if err := n.sendNtfy(ctx, cfg, ev); err != nil {
			logger.Warn("notify ntfy failed", "error", redactError(err), "url", redactSecretURL(cfg.URL))
		}
	}
	for i := range n.cfg.Gotify {
		cfg := &n.cfg.Gotify[i]
		if !wantEvent(cfg.Events, ev.Status) {
			continue
		}
		if err := n.sendGotify(ctx, cfg, ev); err != nil {
			logger.Warn("notify gotify failed", "error", redactError(err), "url", redactSecretURL(cfg.URL))
		}
	}
	if n.cfg.Webhook != nil {
		if err := n.sendWebhook(ctx, n.cfg.Webhook, ev); err != nil {
			logger.Warn("notify webhook failed", "error", redactError(err), "url", redactSecretURL(n.cfg.Webhook.FailURL))
		}
	}
}

// wantEvent events 为空表示 success+failed 都要。
func wantEvent(events []string, status string) bool {
	if len(events) == 0 {
		return true
	}
	for _, e := range events {
		if strings.EqualFold(e, status) {
			return true
		}
	}
	return false
}

func (n *Notifier) sendNtfy(ctx context.Context, cfg *NtfyConfig, ev *RunEvent) error {
	ctx, cancel := context.WithTimeout(ctx, notifyChannelTimeout)
	defer cancel()
	// 局部变量别叫 url:它遮蔽了 net/url 包(importShadow)。
	endpoint := cfg.URL
	if cfg.Topic != "" {
		endpoint = strings.TrimRight(endpoint, "/") + "/" + cfg.Topic
	}
	body := formatBody(ev)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", fmt.Sprintf("GitFerry %s: %s", ev.Status, ev.TaskName))
	req.Header.Set("Priority", priorityOf(ev.Status))
	req.Header.Set("Tags", tagsOf(ev.Status))
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	} else if cfg.User != "" {
		req.SetBasicAuth(cfg.User, cfg.Pass)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	return n.do(req)
}

func (n *Notifier) sendGotify(ctx context.Context, cfg *GotifyConfig, ev *RunEvent) error {
	ctx, cancel := context.WithTimeout(ctx, notifyChannelTimeout)
	defer cancel()
	payload := map[string]any{
		"title":    fmt.Sprintf("GitFerry %s: %s", ev.Status, ev.TaskName),
		"message":  formatBody(ev),
		"priority": gotifyPriority(ev.Status),
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(cfg.URL, "/") + "/message?token=" + cfg.Token
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return n.do(req)
}

func (n *Notifier) do(req *http.Request) error {
	resp, err := n.client.Do(req)
	if err != nil {
		// *url.Error 的 Error() 含**完整 URL** ⇒ Gotify 的 token(在 query 里)
		// 会跟着错误进日志 ⇒ 必须脱敏。
		return redactError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return errors.New(fmt.Sprintf("notify status %d", resp.StatusCode))
	}
	return nil
}

func formatBody(ev *RunEvent) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务: %s (%s)\n", ev.TaskName, ev.TaskKey)
	fmt.Fprintf(&b, "状态: %s  触发: %s\n", ev.Status, ev.Trigger)
	fmt.Fprintf(&b, "耗时: %s\n", ev.Duration.Round(time.Second))
	if ev.Error != "" {
		fmt.Fprintf(&b, "错误: %s\n", ev.Error)
	}
	fmt.Fprintf(&b, "run_id: %d", ev.RunID)
	return b.String()
}

func priorityOf(status string) string {
	if status == "failed" {
		return "high"
	}
	return "default"
}

func tagsOf(status string) string {
	if status == "failed" {
		return "x,rotating_light"
	}
	return "white_check_mark"
}

func gotifyPriority(status string) int {
	if status == "failed" {
		return 8
	}
	return 5
}

// sendWebhook 通用回调:成功/失败分路 POST JSON,可选 HMAC 签名。
func (n *Notifier) sendWebhook(ctx context.Context, cfg *WebhookConfig, ev *RunEvent) error {
	if cfg == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, notifyChannelTimeout)
	defer cancel()
	endpoint := cfg.FailURL
	if ev.Status != "failed" && cfg.SuccessURL != "" {
		endpoint = cfg.SuccessURL
	}
	if endpoint == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"event":       "sync_run",
		"status":      ev.Status,
		"task_key":    ev.TaskKey,
		"task_name":   ev.TaskName,
		"run_id":      ev.RunID,
		"trigger":     ev.Trigger,
		"error":       ev.Error,
		"error_type":  ev.ErrorType,
		"duration_ms": ev.Duration.Milliseconds(),
		"end_at":      ev.EndAt.Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitFerry-Event", "sync_run")
	if cfg.SharedSecret != "" {
		req.Header.Set("X-GitFerry-Signature", signBody(cfg.SharedSecret, payload))
	}
	return n.do(req)
}

// signBody HMAC-SHA256,返回 "sha256=<hex>"。
func signBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ===== 日志脱敏 =====
//
// 通知目标的 URL **不能**原样进日志:
// ① Gotify 的 token 就在 query 里;
// ② healthchecks.io 的 ping UUID 在**路径**里(同样是秘密);
// ③ 任何 webhook 地址都可能是"带凭据的一次性地址"。
// 而 http.Client 返回的 *url.Error 的 Error() 里含**完整 URL** ⇒ 错误信息也要脱敏。

// isSecretParam 判断查询参数名是否是秘密。
func isSecretParam(k string) bool {
	switch strings.ToLower(k) {
	case "token", "access_token", "private_token", "password", "passwd", "secret", "api_key", "apikey", "key":
		return true
	}
	return false
}

// redactSecretURL 脱敏 URL:秘密类查询参数替换掉,路径整体掩掉(路径里可能有 UUID/一次性凭据)。
func redactSecretURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "<unparsable-url>"
	}
	// userinfo 段(https://user:pass@host)同样是凭据,必须掩掉。
	if u.User != nil {
		u.User = url.User("***")
	}
	q := u.Query()
	for k := range q {
		if isSecretParam(k) {
			q.Set(k, "REDACTED")
		}
	}
	u.RawQuery = q.Encode()
	if u.Path != "" && u.Path != "/" {
		u.Path = "/***"
		u.RawPath = ""
	}
	// 再用 guardx 的统一凭据规则兜底(DSN/裸 userinfo/更多 key 形态)。
	return logredact.Redact(u.String())
}

// redactedError 保留原始错误链,但 Error() 输出经统一脱敏。
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// redactError 把错误里的 URL/DSN 凭据脱敏。
func redactError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return &url.Error{Op: ue.Op, URL: redactSecretURL(ue.URL), Err: ue.Err}
	}
	// 非 *url.Error 也可能内嵌 URL/DSN(git stderr、provider 错误等)。
	return &redactedError{msg: logredact.Redact(err.Error()), err: err}
}
