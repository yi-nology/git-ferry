package main

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/oekit/logx"
	"github.com/oekit/pkg/errors"
	"github.com/yi-nology/git-ferry/biz/handler/git_sync"
	"github.com/yi-nology/git-ferry/biz/serve"
	"github.com/yi-nology/git-ferry/internal/agent"
	"github.com/yi-nology/git-ferry/internal/agent/memory"
	"github.com/yi-nology/git-ferry/internal/agent/tools"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/notify"
	"github.com/yi-nology/git-ferry/internal/runwatch"

	// Register all platform backends (GitHub, GitLab, Gitea, etc.)

	_ "github.com/yi-nology/go-git-platform/adapter/all"
)

// logger 是本包的日志出口(经 logx 门面)。
//
// **用 Delegating 而不是 Default()**:包级 var 在 init 时求值,
// 直接捕获 Default() 会永远绑在 init 那一刻的默认 logger 上,
// 消费方随后的 SetDefault 对它无效;Delegating 是**调用时**解析,
// 自动跟随 main() 里装好的后端。
var logger = logx.Delegating("git-ferry")

func main() {
	shellCfg, err := corebridge.LoadShellConfig("conf/config.yaml")
	if err != nil {
		serve.ExitOnFail("load config failed", err)
	}

	serve.SetupLogger(shellCfg.Log.Level, shellCfg.Log.Format)

	// provider 限流指标钩子与 force-push 审批器经 Option 传入，
	// 随 core 构造一次性生效，不再依赖"先于 NewService 调用"的时序约定。
	syncSvc, err := corebridge.NewService(shellCfg.Config,
		corebridge.WithProviderHooks(git_sync.ProviderHooks()),
	)
	if err != nil {
		serve.ExitOnFail("init sync service failed", err)
	}

	if err := syncSvc.Start(); err != nil {
		serve.ExitOnFail("start sync service failed", err)
	}

	git_sync.SetSyncServiceGetter(func() *corebridge.Service {
		return syncSvc
	})
	git_sync.SetAPIKey(shellCfg.APIKey)
	git_sync.SetAPIKeyRole(shellCfg.APIKeyRole)
	// force-push 审批存储随 core NewService 建立（<backup_dir>/force-push-approvals.json），
	// 执行器分歧保护默认回调该存储；HTTP 端点见 forcepush_approval.go。
	if shellCfg.GitServe != nil {
		git_sync.SetGitServe(shellCfg.GitServe.Enabled, shellCfg.GitServe.BasePath, shellCfg.GitServe.PublicRead)
	}
	if shellCfg.OIDC != nil && shellCfg.OIDC.Enabled {
		git_sync.SetOIDCConfig(&git_sync.OIDCConfig{
			Enabled:     shellCfg.OIDC.Enabled,
			Secret:      shellCfg.OIDC.Secret,
			Issuer:      shellCfg.OIDC.Issuer,
			Audience:    shellCfg.OIDC.Audience,
			RoleClaim:   shellCfg.OIDC.RoleClaim,
			UserClaim:   shellCfg.OIDC.UserClaim,
			DefaultRole: shellCfg.OIDC.DefaultRole,
		})
	}

	// ===== E1 身份：认证运行时配置 + 首管理员 =====
	authCfg := shellCfg.Auth
	if authCfg != nil {
		git_sync.SetAuthRuntime(git_sync.AuthRuntime{
			SessionCookie:  authCfg.Session.CookieName,
			CSRFCookie:     authCfg.Session.CSRFCookieName,
			IdleTTL:        time.Duration(authCfg.Session.IdleTTLMinutes) * time.Minute,
			AbsoluteTTL:    time.Duration(authCfg.Session.AbsoluteTTLHours) * time.Hour,
			CookieSecure:   authCfg.Session.CookieSecure,
			MaxFailures:    authCfg.Login.MaxFailures,
			WindowMinutes:  authCfg.Login.WindowMinutes,
			IPPerMinute:    authCfg.Login.IPPerMinute,
			MinPasswordLen: authCfg.Password.MinLength,
			MaxPasswordLen: authCfg.Password.MaxLength,
		})
		syncSvc.Auth().SetPasswordPolicy(authCfg.Password.MinLength, authCfg.Password.MaxLength)
	}
	if n, nerr := syncSvc.Auth().UserCount(context.Background()); nerr == nil && n == 0 {
		username := "admin"
		//nolint:gosec // 这是环境变量名，不是凭据值
		passwordEnv := "GIT_SYNC_BOOTSTRAP_ADMIN_PASSWORD"
		if authCfg != nil {
			if authCfg.Bootstrap.AdminUsername != "" {
				username = authCfg.Bootstrap.AdminUsername
			}
			if authCfg.Bootstrap.PasswordEnv != "" {
				passwordEnv = authCfg.Bootstrap.PasswordEnv
			}
		}
		pw := os.Getenv(passwordEnv)
		generated := false
		if pw == "" {
			// 存量部署（已配置共享 API Key）允许生成随机密码：不能因为升级本身
			// 把老部署挡在门外；共享 Key 仍可登录并映射到该 bootstrap 管理员。
			if shellCfg.Server.Mode == "release" && shellCfg.APIKey == "" {
				serve.ExitOnFail("首次启动需要 "+passwordEnv+"（release 模式且未配置共享 API Key）", nil)
			}
			pw, err = corebridge.GeneratePassword()
			if err != nil {
				serve.ExitOnFail("生成管理员密码失败", err)
			}
			generated = true
		}
		if _, berr := syncSvc.Auth().BootstrapAdmin(context.Background(), username, pw); berr != nil {
			serve.ExitOnFail("创建首管理员失败", berr)
		}
		if generated {
			// 随机密码落 0600 文件而不是日志:logx 的 secretLogKeys 含 "password",
			// 打日志恒被掩码成 ***,没人能看到 ⇒ 无共享 Key 的首启直接全员锁死。
			// 文件在 data/(运行时目录);首次登录改密后即可删除。
			pwFile := "data/bootstrap-admin-password.txt"
			//nolint:gosec // G703:路径是编译期常量(非用户输入),污点分析误报
			if werr := os.WriteFile(pwFile, []byte(username+":"+pw+"\n"), 0o600); werr != nil {
				logger.Error("bootstrap admin password 写盘失败,首登凭据以环境变量为准",
					"path", pwFile, "error", werr)
			} else {
				logger.Warn("bootstrap admin password generated — 见文件,登录后立即修改并删除",
					"username", username, "file", pwFile)
			}
		}
	}

	// AI 助手:yaml 默认 + data/ai-settings.json 界面覆盖;未启用 → Runner=nil,端点 501
	yamlAI, err := agent.LoadConfig("conf/config.yaml")
	if err != nil {
		serve.ExitOnFail("load ai config failed", err)
	}
	aiStore, err := agent.OpenSettings("data/ai-settings.json")
	if err != nil {
		serve.ExitOnFail("open ai settings failed", err)
	}
	cur := aiStore.Get()
	aiSettings := agent.MergeSettings(yamlAI, &cur)
	// 注入 yaml 段:设置页要显示**生效**配置(设置文件只是覆盖层)
	git_sync.SetAIYamlConfig(yamlAI)

	var aiRunnerMu sync.RWMutex
	var aiRunner *agent.Runner

	buildRunner := func(st *agent.Settings) (*agent.Runner, error) {
		if st == nil || !st.Enabled {
			return nil, nil
		}
		cfg := st.ToConfig()
		// yaml-only 基础设施字段(界面不可改、不进设置文件覆盖层):从启动
		// 时的 yaml 段回填 —— ToConfig 从零构造会把它们全丢(memory_path/
		// agent_db 配了不生效的坑,cluster_dsn_env 同此)。
		if cfg.MemoryPath == "" {
			cfg.MemoryPath = yamlAI.MemoryPath
		}
		if cfg.AgentDB == "" {
			cfg.AgentDB = yamlAI.AgentDB
		}
		if cfg.ClusterDSNEnv == "" {
			cfg.ClusterDSNEnv = yamlAI.ClusterDSNEnv
		}
		apiKey := st.APIKey
		if apiKey == "" {
			apiKey = agent.APIKeyFromEnv()
		}
		if err := cfg.Validate(apiKey); err != nil {
			return nil, err
		}
		memPath := cfg.MemoryPath
		if memPath == "" {
			memPath = "data/ai-memory.json"
		}
		// 内置后端的会话检查点库:与记忆文件同目录(显式配置优先)。
		if cfg.AgentDB == "" {
			cfg.AgentDB = memPath[:max(0, len(memPath)-len("/ai-memory.json"))] + "/agent-sessions.db"
		}
		memStore, err := memory.Open(memPath)
		if err != nil {
			return nil, err
		}
		cfg.MemoryManifest = agent.MemoryManifest(memStore, 10)
		// 执行后端:内置 eino 助手 / 外部 coding agent(acpx / 原生 ACP)。
		// 后端是**可插拔**的,门面(Runner)不变。
		eng, err := buildAIEngine(cfg, apiKey, syncSvc, syncSvc, shellCfg)
		if err != nil {
			return nil, err
		}
		// 委派执行器:即便主后端是内置助手,也允许把编码任务派给外部 agent。
		attachDelegator(cfg, eng, shellCfg)
		r := agent.NewRunner(eng, cfg.MaxConcurrentChats)
		r.SetMemory(agent.NewMemBridge(memStore), agent.MemoryManifest(memStore, 10))
		r.SetPolicy(tools.NewPolicy())
		agent.SetPersistDir(memPath[:max(0, len(memPath)-len("/ai-memory.json"))] + "/ai-tool-output")
		logAIBackend(cfg, eng)
		return r, nil
	}

	// 启动时按合并结果构建(启用失败不退出:设置页可改后热生效)
	if r, err := buildRunner(&aiSettings); err != nil {
		logger.Warn("ai disabled at boot, fix via settings page", "error", err)
	} else {
		aiRunnerMu.Lock()
		aiRunner = r
		aiRunnerMu.Unlock()
		if r != nil {
			logger.Info("ai tools: policy=default, persist=on")
		}
	}

	git_sync.SetAgentRunner(func() *agent.Runner {
		aiRunnerMu.RLock()
		defer aiRunnerMu.RUnlock()
		return aiRunner
	})
	git_sync.SetAISettingsStore(func() *agent.SettingsStore { return aiStore })
	git_sync.SetAIRebuildRunner(func(st *agent.Settings) error {
		r, err := buildRunner(st)
		if err != nil {
			return err
		}
		aiRunnerMu.Lock()
		old := aiRunner
		aiRunner = r
		aiRunnerMu.Unlock()
		// **关掉旧后端**:外部后端每个会话对应一个长驻 agent 子进程,
		// 换后端不关旧的话,机器上会攒下一堆孤儿进程。
		if old != nil {
			if cerr := old.Close(); cerr != nil {
				logger.Warn("close previous ai backend failed", "error", cerr)
			}
		}
		return nil
	})

	// 同步策略模板库已随 core NewService 打开（cfg.Templates.Path，默认 data/templates.json）

	// 通知矩阵 + 运行观察(失败补偿)
	// notify 段在配置中缺省时 shellCfg.Notify 为 nil,取字段前先判空
	notifier := notify.New(shellCfg.Notify)
	var hbCfg *notify.HeartbeatConfig
	if shellCfg.Notify != nil {
		hbCfg = shellCfg.Notify.Heartbeat
	}
	hb := notify.NewHeartbeat(hbCfg)
	watchCfg := runwatch.Config{}
	if shellCfg.RunWatch != nil {
		watchCfg = runwatch.Config{
			Mode:            shellCfg.RunWatch.Mode,
			IntervalSeconds: shellCfg.RunWatch.IntervalSeconds,
			HistoryLimit:    shellCfg.RunWatch.HistoryLimit,
			Retry: runwatch.RetryConfig{
				MaxAutoRetries:  shellCfg.RunWatch.Retry.MaxAutoRetries,
				CooldownMinutes: shellCfg.RunWatch.Retry.CooldownMinutes,
			},
		}
	}
	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()
	watcher := runwatch.New(syncSvc, notifier, hb, watchCfg)
	watcher.Start(watchCtx)
	if hb != nil {
		hb.Start(watchCtx)
	}

	// server 全局 body 上限与 webhook 限值解耦:webhook.max_body_size 只管
	// webhook 端点(端点内另行精确限制),全局上限只允许被抬高、不被调小 ——
	// 否则把该值调小(如 1MB)会连坐 AI chat / metadata-restore / 批量导入
	// 全部 413,而配置名看起来只与 webhook 相关,排障方向完全错位。
	serverBody := shellCfg.Webhook.MaxBodySize
	if serverBody < 10<<20 {
		serverBody = 10 << 20
	}
	// ClientIP 信任边界(P2b):解析可信代理网段(非法 CIDR fail-fast 拒启)。
	// 空 = 不信任任何代理头;反代/Ingress 部署必须配 server.trusted_proxies。
	serveCfg := serve.Config{
		Host:        shellCfg.Server.Host,
		Port:        shellCfg.Server.Port,
		MaxBodySize: serverBody,
	}
	var proxyCIDRs []*net.IPNet
	for _, raw := range shellCfg.Server.TrustedProxies {
		s := strings.TrimSpace(raw)
		if _, _, err := net.ParseCIDR(s); err != nil {
			if ip := net.ParseIP(s); ip != nil {
				s = ip.String() + "/32"
				if ip.To4() == nil {
					s = ip.String() + "/128"
				}
			} else {
				serve.ExitOnFail("server.trusted_proxies 含非法 CIDR: "+raw, errors.New("invalid trusted proxy"))
			}
		}
		_, cidr, err := net.ParseCIDR(s)
		if err != nil {
			serve.ExitOnFail("server.trusted_proxies 解析失败", err)
		}
		proxyCIDRs = append(proxyCIDRs, cidr)
	}
	serveCfg.SetTrustedProxies(proxyCIDRs, []string{"X-Forwarded-For", "X-Real-IP"})
	h := serve.New(serveCfg, git_sync.MetricsMiddleware())

	cleanup := func() {
		watchCancel()
		// 退出前关掉 AI 后端(关外部 agent 子进程)
		aiRunnerMu.Lock()
		runner := aiRunner
		aiRunnerMu.Unlock()
		if runner != nil {
			if err := runner.Close(); err != nil {
				logger.Warn("close ai backend failed", "error", err)
			}
		}
		syncSvc.Stop()
		// 排空在途通知:syncSvc.Stop 等完运行收尾后,最后一批
		// (失败补偿/演练/漂移告警)的异步发送在此有界等待,不再被退出杀掉。
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 6*time.Second)
		if pending := notifier.Close(drainCtx); pending > 0 {
			logger.Warn("notify drain timeout, in-flight notifications dropped", "pending", pending)
		}
		drainCancel()
		// webhook 限流器带后台空闲回收 goroutine,退出前关闭
		git_sync.CloseWebhookRateLimiter()
	}
	if err := serve.Run(h, cleanup); err != nil {
		serve.ExitOnFail("server exited with error", err)
	}
}
