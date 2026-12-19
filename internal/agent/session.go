package agent

import (
	"context"
	"github.com/oekit/pkg/errors"
	"sync"
	"time"

	"github.com/oekit/authx/uidgen"
	"github.com/oekit/concurrency/loop"
	"github.com/oekit/concurrency/singleflight"
	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
	"github.com/yi-nology/git-ferry/internal/agent/engine"
)

// ErrSessionNotFound 会话不存在或已过期。
var ErrSessionNotFound = errors.New("ai_session_not_found")

const (
	sessionTTL       = 30 * time.Minute
	sessionMaxRounds = 20
)

// Message 一轮对话中的一条消息。
type Message struct {
	Role    string // user | assistant
	Content string
}

// Session 一次对话上下文。字段由 SessionStore 管理,外部只读;
// 确认相关方法见 confirm.go(实现 tools.SessionScope 适配,见 runner.go)。
type Session struct {
	ID        string
	Messages  []Message // 已完成轮次(不含进行中输出),超过 maxRounds 淘汰最旧
	CreatedAt time.Time
	LastAt    time.Time

	store *SessionStore

	pending *PendingConfirm // 待确认的危险工具调用(同一时刻至多一个)

	muConfirm    sync.Mutex
	lastConfirm  *PendingConfirm // 最近一次发给前端的确认请求(取即清空)
	consumedTool string          // 确认后直达执行的放行标记
	consumedArgs string

	muPerm   sync.Mutex
	permMode string // 本会话的工具权限模式(空 = 用进程级默认档)

	// muMsgs 保护「无 store 的游离 Session」的消息追加。
	muMsgs sync.Mutex
}

// SessionStore 内存会话存储。缺省服务重启即失效(前端收到 404 后重开会话);
// 注入 rebuilder 后,内存 miss/过期会先尝试从持久化检查点重建(见 Get)。
type SessionStore struct {
	mu        sync.Mutex
	sessions  map[string]*Session
	ttl       time.Duration
	maxRounds int
	// rebuilder 可选重建钩子(后端有持久化检查点时由 Runner 注入):
	// 内存 miss/过期时把检查点历史投影回来,同一 session_id 继续聊。
	// nil = 旧行为(重启即 404)。
	rebuilder func(id string) (msgs []Message, permMode string, ok bool)
	// rebuilds 重建单飞(按 id):同 id 并发 Get 只重建一次;重建的
	// PG/磁盘 I/O 在锁外跑,不阻塞其它会话(见 Get 注释)。
	rebuilds *singleflight.Flight[rebuiltSession]
	// onEvict 可选回收钩子:janitor 删除过期会话后回调(后端用于丢弃
	// 该会话的轨迹投影,防长驻进程内存随会话数无界增长)。nil = 不回调。
	onEvict func(id string)
}

// rebuiltSession 重建产物(单飞跨 goroutine 传递的最小载荷)。
type rebuiltSession struct {
	msgs     []Message
	permMode string
}

func NewSessionStore(ttl time.Duration, maxRounds int) *SessionStore {
	return &SessionStore{
		sessions:  make(map[string]*Session),
		ttl:       ttl,
		maxRounds: maxRounds,
		rebuilds:  singleflight.New[rebuiltSession](),
	}
}

func (st *SessionStore) Create() *Session {
	now := time.Now()
	s := &Session{ID: uidgen.UUIDWithHyphen(), CreatedAt: now, LastAt: now, store: st}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sessions[s.ID] = s
	return s
}

// SetRebuilder 注入重建钩子(可选;nil = 重启即 404 的旧行为)。
// 由 Runner 构造时按后端可选能力(engine.SessionRebuilder)装配。
func (st *SessionStore) SetRebuilder(fn func(id string) (msgs []Message, permMode string, ok bool)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.rebuilder = fn
}

// SetOnEvict 注入会话回收钩子(可选;nil = 不回调)。
// 由 Runner 构造时按后端可选能力(轨迹投影回收)装配。
func (st *SessionStore) SetOnEvict(fn func(id string)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.onEvict = fn
}

// Get 取会话。内存 miss 或超过 TTL 时走重建钩子:后端检查点还在 ⇒
// 把历史投影回来(同一 session_id 继续聊,拿到全新 TTL);重建也不成立
// 才 ErrSessionNotFound。过期的内存行先删再重建,不留半截状态。
//
// 重建在**锁外**单飞执行(oekit singleflight,按 id 单飞):cluster 后端的
// rebuilder 含 PG I/O(最坏 5s 超时),锁内执行会把所有会话的
// Get/Append/Snapshot 全部停摆在同一把 store 锁上(PG 抖动放大成全局停摆)。
// 单飞保留「同 id 并发 Get 只重建一次」的原子性 —— 与旧锁内实现等价,
// 但其余会话不持锁、互不受影响。
func (st *SessionStore) Get(id string) (*Session, error) {
	st.mu.Lock()
	s, ok := st.sessions[id]
	if ok {
		if time.Since(s.LastAt) <= st.ttl {
			st.mu.Unlock()
			return s, nil
		}
		delete(st.sessions, id) // 过期即删;重建成功则以全新 TTL 回注
	}
	rebuilder := st.rebuilder
	st.mu.Unlock()
	if rebuilder == nil {
		return nil, ErrSessionNotFound
	}
	got, err := st.rebuilds.Do(context.Background(), id, func(context.Context) (rebuiltSession, error) {
		msgs, permMode, built := rebuilder(id)
		if !built {
			return rebuiltSession{}, ErrSessionNotFound
		}
		// 与 Append 同口径:超限淘汰最旧,重建出的输入面不比活跃会话宽。
		if maxMsgs := st.maxRounds * 2; len(msgs) > maxMsgs {
			msgs = msgs[len(msgs)-maxMsgs:]
		}
		return rebuiltSession{msgs: msgs, permMode: permMode}, nil
	})
	if err != nil {
		return nil, err
	}
	// 回注前复查:单飞等待方可能发现首个调用方已回注(或期间有新消息)。
	st.mu.Lock()
	defer st.mu.Unlock()
	if s, ok := st.sessions[id]; ok {
		return s, nil
	}
	now := time.Now()
	s = &Session{ID: id, Messages: got.msgs, CreatedAt: now, LastAt: now, permMode: got.permMode, store: st}
	st.sessions[id] = s
	return s, nil
}

// Append 追加消息并把会话压入活跃态;超过 maxRounds(×2 条)淘汰最旧轮次。
func (st *SessionStore) Append(s *Session, role, content string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s.Messages = append(s.Messages, Message{Role: role, Content: content})
	maxMsgs := st.maxRounds * 2
	if len(s.Messages) > maxMsgs {
		s.Messages = s.Messages[len(s.Messages)-maxMsgs:]
	}
	s.LastAt = time.Now()
}

// Snapshot 返回会话消息的拷贝:构建模型输入用,避免与并发 Append 竞态。
func (st *SessionStore) Snapshot(s *Session) []Message {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]Message, len(s.Messages))
	copy(out, s.Messages)
	return out
}

// history 返回中立历史(engine.Turn),供后端拼装上下文。
// 走 store 加锁:与并发 Append 竞态时不能读到半截消息。
func (st *SessionStore) history(s *Session) []engine.Turn {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]engine.Turn, 0, len(s.Messages))
	for _, m := range s.Messages {
		out = append(out, engine.Turn{Role: m.Role, Content: m.Content})
	}
	return out
}

// SessionID 会话标识(engine.Session 契约)。
func (s *Session) SessionID() string { return s.ID }

// History 会话历史拷贝(engine.Session 契约)。
func (s *Session) History() []engine.Turn {
	if s.store == nil {
		return nil
	}
	return s.store.history(s)
}

// Append 追加一条消息(engine.Session 契约)。
//
// 走 store 而不是直接改 s.Messages:store.Append 还负责
// 淘汰超出 maxRounds 的旧消息并刷新活跃时间。
func (s *Session) Append(role, content string) {
	if s.store != nil {
		s.store.Append(s, role, content)
		return
	}
	// 无 store 的游离 Session(测试构造):自行追加。
	s.muMsgs.Lock()
	defer s.muMsgs.Unlock()
	s.Messages = append(s.Messages, Message{Role: role, Content: content})
}

// StartJanitor 启动周期性过期回收:Get 只做惰性清理,再无人访问的会话
// (如爬虫创建后即弃)靠 janitor 兜底,防止 map 只增不减。
// loop 契约:单轮 panic 收编(循环存活)、忙时丢 tick;FirstDelay=interval 保持
// 旧 ticker 语义(首次清扫在 interval 后)。
func (st *SessionStore) StartJanitor(ctx context.Context, interval time.Duration) {
	loop.Run(ctx, loop.Config{Interval: interval, FirstDelay: interval, Name: "agent-session-janitor"},
		func(_ context.Context) {
			var evicted []string
			st.mu.Lock()
			now := time.Now()
			for id, s := range st.sessions {
				if now.Sub(s.LastAt) > st.ttl {
					delete(st.sessions, id)
					evicted = append(evicted, id)
				}
			}
			onEvict := st.onEvict
			st.mu.Unlock()
			// 回调在锁外:后端回收的是自己的内存投影,trace.Reset 自带锁,
			// 不重入本 store。
			if onEvict != nil {
				for _, id := range evicted {
					onEvict(id)
				}
			}
		})
}

// SetPending 在会话上登记一次待确认调用(代理给 Session 的接口适配)。
func (s *Session) SetPending(toolName, argsJSON string) (string, error) {
	if s.store == nil {
		return "", errors.New("session 未关联 store")
	}
	return s.store.setPending(s, toolName, argsJSON)
}

// ConsumePending 校验并消费待确认调用(handler 确认路径调用)。
func (s *Session) ConsumePending(toolName, token string) (string, error) {
	if s.store == nil {
		return "", errors.New("session 未关联 store")
	}
	return s.store.consumePending(s, toolName, token)
}

// ConsumeConsumed 一次性取走"确认后执行"放行标记(实现 tools.SessionScope)。
func (s *Session) ConsumeConsumed(toolName, argsJSON string) bool {
	return s.ConsumeConsumedPending(toolName, argsJSON)
}

// SetPermissionMode 记录本会话的工具权限模式(实现 tools.SessionScope)。
//
// **会话级**:切档只影响本会话 —— 之前档位是**进程级单例**,
// 一个会话切成只读,会连带把**其他所有会话**的写操作都拒掉(跨会话 DoS)。
func (s *Session) SetPermissionMode(mode string) bool {
	if s == nil {
		return false
	}
	s.muPerm.Lock()
	defer s.muPerm.Unlock()
	s.permMode = mode
	return true
}

// PermissionMode 取本会话显式设过的权限模式;空串表示没设过。
func (s *Session) PermissionMode() string {
	if s == nil {
		return ""
	}
	s.muPerm.Lock()
	defer s.muPerm.Unlock()
	return s.permMode
}

// Compact 会话历史压缩:超过 max 条时保留 system+最近 N 条,
// 中间插入压缩摘要占位,防止上下文无限膨胀。
// 借鉴 zcode compact:远古细节丢弃,近期事实保留。
func (st *SessionStore) Compact(s *Session, max int) int {
	if max <= 0 {
		max = 40
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(s.Messages) <= max {
		return 0
	}
	keep := max - 2
	dropped := len(s.Messages) - keep
	summary := Message{
		Role:    "system",
		Content: "[上下文已压缩] 更早 " + strutil.Itoa(dropped) + " 条对话已省略,仅保留关键结论。",
	}
	tail := append([]Message{summary}, s.Messages[len(s.Messages)-keep:]...)
	s.Messages = tail
	return dropped
}
