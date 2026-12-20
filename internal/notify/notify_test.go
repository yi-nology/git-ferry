package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotifyRun_NtfyAndGotify(t *testing.T) {
	var ntfyHits, gotifyHits int32
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&ntfyHits, 1)
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		assert.NotEmpty(t, r.Header.Get("Title"))
		w.WriteHeader(200)
	}))
	defer ntfy.Close()
	gotify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&gotifyHits, 1)
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Contains(t, body["title"], "failed")
		w.WriteHeader(200)
	}))
	defer gotify.Close()

	n := New(&Config{
		Ntfy:   []NtfyConfig{{URL: ntfy.URL, Token: "tok"}},
		Gotify: []GotifyConfig{{URL: gotify.URL, Token: "gt"}},
	})
	n.NotifyRun(&RunEvent{TaskKey: "t1", TaskName: "T1", Status: "failed", Error: "boom"})
	// 异步发送,等待短暂
	time.Sleep(200 * time.Millisecond)
	assert.GreaterOrEqual(t, atomic.LoadInt32(&ntfyHits), int32(1))
	assert.GreaterOrEqual(t, atomic.LoadInt32(&gotifyHits), int32(1))
}

func TestNotifyRun_OnlyFailSkipsSuccess(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	n := New(&Config{OnlyFail: true, Ntfy: []NtfyConfig{{URL: srv.URL}}})
	n.NotifyRun(&RunEvent{Status: "success"})
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, int32(0), atomic.LoadInt32(&hits))
}

func TestWantEvent(t *testing.T) {
	assert.True(t, wantEvent(nil, "success"))
	assert.True(t, wantEvent([]string{"failed"}, "failed"))
	assert.False(t, wantEvent([]string{"failed"}, "success"))
}

func TestHeartbeat_FailThenSuccess(t *testing.T) {
	var fail, ok int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&fail, 1)
		assert.Contains(t, r.URL.Path, "/fail")
		w.WriteHeader(200)
	}))
	defer failSrv.Close()
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&ok, 1)
		w.WriteHeader(200)
	}))
	defer okSrv.Close()

	h := NewHeartbeat(&HeartbeatConfig{
		SuccessURLs: []string{okSrv.URL + "/ping"},
		FailURLs:    []string{failSrv.URL + "/ping"},
	})
	h.MarkResult(true)
	assert.GreaterOrEqual(t, atomic.LoadInt32(&fail), int32(1))
	// 失败悬挂期间成功不打成功分路
	before := atomic.LoadInt32(&ok)
	h.MarkResult(false)
	assert.Equal(t, before, atomic.LoadInt32(&ok))
}

func TestSendWebhook_Signed(t *testing.T) {
	var gotBody []byte
	var gotSig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get("X-GitFerry-Signature")
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotBody = buf
		w.WriteHeader(200)
	}))
	defer srv.Close()

	n := New(&Config{Webhook: &WebhookConfig{
		FailURL:      srv.URL,
		SharedSecret: "s3cret",
	}})
	n.pushAll(context.Background(), &RunEvent{
		TaskKey: "t1", Status: "failed", Error: "boom",
		EndAt: time.Now(),
	})
	require.NotEmpty(t, gotSig)
	assert.True(t, strings.HasPrefix(gotSig, "sha256="))
	// 签名可复验
	assert.Equal(t, signBody("s3cret", gotBody), gotSig)
}

// TestNotifyDrift_HasNoLifecycleFilter 漂移告警恒发:OnlyFail(生命周期
// 过滤)对它不生效——漂移是低频运维告警,不得被 success/failed 过滤静默。
// (NotifyRun 在 OnlyFail 下会跳过 success;NotifyDrift 不看 OnlyFail。)
func TestNotifyDrift_HasNoLifecycleFilter(t *testing.T) {
	cfg := &Config{OnlyFail: true} // 生命周期过滤打开
	n := New(cfg)
	assert.NotPanics(t, func() {
		n.NotifyDrift(&DriftEvent{TaskKey: "t", Status: "drift", Message: "m"})
		n.NotifyDrift(nil)
		var nilN *Notifier
		nilN.NotifyDrift(&DriftEvent{TaskKey: "t"})
	})
	// 对照:NotifyRun 在 OnlyFail+success 下被过滤(不 panic 即可,行为由
	// wantEvent 单测覆盖)——此处只钉 NotifyDrift 的 nil/未启用安全。
}

// ===== 停机排空(生命周期 join) =====
//
// 旧实现:NotifyRun/NotifyDrift/NotifyDrillFailure 用 async.GoSafe 发射后
// 不等,进程退出时在途通知直接被杀 —— durable 路径可补投,但 drift/drill
// 这类恒发告警的最后一批会静默丢失。修复:所有异步发送进 WaitGroup,
// Close(ctx) 有界等待在途发送收尾。

// TestNotifyClose_DrainsInFlight Close 必须等在途发送真正送达(到达断言
// 在 Close 返回前完成)。
func TestNotifyClose_DrainsInFlight(t *testing.T) {
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived <- struct{}{}
		<-release // 模拟慢渠道:已收到请求但还没返回
		w.WriteHeader(200)
	}))
	defer srv.Close()
	defer close(release)

	n := New(&Config{Webhook: &WebhookConfig{FailURL: srv.URL}})
	n.NotifyRun(&RunEvent{TaskKey: "t1", Status: "failed", EndAt: time.Now()})

	// Close 返回前请求必须已到达服务端(prove join,不是 fire-and-forget)
	closeDone := make(chan int, 1)
	go func() { closeDone <- n.Close(context.Background()) }()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("Close 期间在途请求未送达")
	}
	assert.Equal(t, 0, <-closeDone, "排空完成后 pending 必须为 0")
}

// TestNotifyClose_TimeoutReportsPending 渠道挂死时 Close 限时返回并
// 报告未完成数量(供停机日志留痕),绝不无限阻塞退出路径。
func TestNotifyClose_TimeoutReportsPending(t *testing.T) {
	// handler 阻在显式 release channel 上(defer LIFO:先 close 再
	// srv.Close),不依赖「客户端断开 ⇒ 服务端 r.Context() 触发」——
	// httptest 回环拓扑里该传播不可靠(select{} 挂死曾把进程拖到 600s)。
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()    // LIFO 最后执行
	defer close(release) // LIFO 先执行:放行 handler,Close 不阻塞

	n := New(&Config{Webhook: &WebhookConfig{FailURL: srv.URL}})
	n.NotifyRun(&RunEvent{TaskKey: "t1", Status: "failed", EndAt: time.Now()})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	pending := n.Close(ctx)
	assert.Greater(t, pending, 0, "超时后必须报告仍有在途通知")
}

// TestNotifyClose_IdempotentAndSafe Close 可重复调用;零值/nil 安全。
func TestNotifyClose_IdempotentAndSafe(t *testing.T) {
	n := New(nil)
	assert.Equal(t, 0, n.Close(context.Background()))
	assert.Equal(t, 0, n.Close(context.Background()))
	var nilN *Notifier
	assert.Equal(t, 0, nilN.Close(context.Background()))
}
