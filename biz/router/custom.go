package router

import (
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/adaptor"
	"github.com/hertz-contrib/requestid"
	hertzmetrics "github.com/oekit/hertz/metrics"
	handler "github.com/yi-nology/git-ferry/biz/handler"
	"github.com/yi-nology/git-ferry/biz/handler/git_sync"
	routergitsync "github.com/yi-nology/git-ferry/biz/router/git_sync"
	"github.com/yi-nology/git-ferry/internal/gitserve"
	"github.com/yi-nology/git-ferry/internal/mcp"
	"github.com/yi-nology/git-ferry/internal/pkg/swagger"
)

// CustomizedRegister 注册非 IDL 生成的定制路由（探活、webhook、指标、运维补偿）。
// 公网壳与内网壳共用；hz 重新生成 main 侧 customizedRegister 时应转调此处。
func CustomizedRegister(r *server.Hertz) {
	// Liveness probe (no auth, no middleware)
	r.GET("/ping", handler.Ping)

	// Readiness probe (checks database and Redis, no auth)
	r.GET("/health", git_sync.HealthCheck)

	// Prometheus 指标(公开,供抓取端拉取):oekit 全局注册表,含壳层业务指标 + Go runtime/process
	r.GET("/metrics", hertzmetrics.MetricsHandler())

	// Webhook 接收端点（带速率限制，不走 API 鉴权）
	//
	// 用 catch-all(*repoKey)而不是 :repoKey:仓库 key 的标准形态是 "owner/repo"
	// (含斜杠),而 :repoKey 只匹配**单段**路径 —— owner/repo 的 webhook 会直接 404,
	// 也就是"在平台侧注册了 webhook,平台推过来却被路由丢掉"。
	r.POST("/api/webhook/receive/*repoKey", git_sync.RateLimitMiddleware(), git_sync.ReceiveWebhook)

	// ===== E1 身份与会话 =====
	// 登录是公开入口：单独分组，只挂 requestid（不能进 _apiMw() 的 AuthMiddleware）。
	authPublic := r.Group("/api/v1/auth", requestid.New(), git_sync.NoStore)
	authPublic.POST("/login", git_sync.Login)

	authAPI := r.Group("/api/v1/auth",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	authAPI.GET("/me", git_sync.Me)
	authAPI.POST("/logout", git_sync.Logout)
	authAPI.POST("/password", git_sync.ChangePassword)
	authAPI.GET("/sessions", git_sync.ListMySessions)
	authAPI.POST("/sessions/:id/revoke", git_sync.RevokeMySession)
	authAPI.GET("/keys", git_sync.ListMyAPIKeys)
	authAPI.POST("/keys", git_sync.CreateMyAPIKey)
	authAPI.POST("/keys/:id/revoke", git_sync.RevokeMyAPIKey)

	usersAPI := r.Group("/api/v1/users",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	usersAPI.GET("", git_sync.ListUsers)
	usersAPI.POST("", git_sync.CreateUser)
	usersAPI.PATCH("/:id", git_sync.UpdateUser)
	usersAPI.POST("/:id/role", git_sync.SetUserRole)
	usersAPI.POST("/:id/status", git_sync.SetUserStatus)
	usersAPI.POST("/:id/password/reset", git_sync.ResetUserPassword)
	usersAPI.GET("/:id/sessions", git_sync.ListUserSessions)
	usersAPI.POST("/:id/sessions/revoke-all", git_sync.RevokeUserSessions)

	keysAPI := r.Group("/api/v1/api-keys",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	keysAPI.GET("", git_sync.AdminListAPIKeys)
	keysAPI.POST("", git_sync.AdminCreateAPIKey)
	keysAPI.POST("/:id/revoke", git_sync.AdminRevokeAPIKey)

	// ===== E2 项目作用域：项目 / 用户组 / 项目授权 =====
	// 读放开（任意已认证用户），管理动作在 handler 内按全局/项目角色决策。
	projectsAPI := r.Group("/api/v1/projects",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	projectsAPI.GET("", git_sync.ListProjects)
	projectsAPI.POST("", git_sync.CreateProject)
	projectsAPI.POST("/:id/update", git_sync.UpdateProject)
	projectsAPI.GET("/:id/grants", git_sync.ListProjectGrants)
	projectsAPI.POST("/:id/grants", git_sync.SetProjectGrant)
	projectsAPI.POST("/:id/grants/:grantId/delete", git_sync.DeleteProjectGrant)
	projectsAPI.POST("/:id/move", git_sync.MoveProjectResource)

	// ===== 仓库搬迁双写 M1：活动/仓库对/阶段动作 =====
	migrationAPI := r.Group("/api/v1",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	migrationAPI.GET("/migrations", git_sync.ListMigrations)
	migrationAPI.GET("/migration", git_sync.GetMigration)
	migrationAPI.POST("/migration/create", git_sync.ProjectWriteGuard(), git_sync.CreateMigration)
	migrationAPI.POST("/migration/update", git_sync.ProjectWriteGuard(), git_sync.UpdateMigration)
	migrationAPI.POST("/migration/repo/add", git_sync.ProjectWriteGuard(), git_sync.AddMigrationRepo)
	migrationAPI.POST("/migration/prepare", git_sync.ProjectWriteGuard(), git_sync.PrepareMigration)
	migrationAPI.POST("/migration/verify", git_sync.ProjectWriteGuard(), git_sync.VerifyMigration)
	migrationAPI.POST("/migration/cutover", git_sync.ProjectWriteGuard(), git_sync.CutoverMigration)
	migrationAPI.POST("/migration/rollback", git_sync.ProjectWriteGuard(), git_sync.RollbackMigration)
	migrationAPI.GET("/migration/runs", git_sync.ListMigrationRuns)
	migrationAPI.GET("/migration/parity", git_sync.GetMigrationParity)
	// M3 运维面：仓库对列表 + 奇偶校验豁免。
	migrationAPI.GET("/migration/repos", git_sync.ListMigrationRepos)
	migrationAPI.GET("/migration/waivers", git_sync.ListMigrationWaivers)
	migrationAPI.POST("/migration/waiver", git_sync.ProjectWriteGuard(), git_sync.AddMigrationWaiver)
	migrationAPI.POST("/migration/waiver/delete", git_sync.ProjectWriteGuard(), git_sync.DeleteMigrationWaiver)

	groupsAPI := r.Group("/api/v1/groups",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	groupsAPI.GET("", git_sync.ListGroups)
	groupsAPI.POST("", git_sync.CreateGroup)
	groupsAPI.POST("/:id/update", git_sync.UpdateGroup)
	groupsAPI.POST("/:id/delete", git_sync.DeleteGroup)
	groupsAPI.GET("/:id/members", git_sync.ListGroupMembers)
	groupsAPI.POST("/:id/members", git_sync.AddGroupMember)
	groupsAPI.POST("/:id/members/delete", git_sync.RemoveGroupMember)

	directoryAPI := r.Group("/api/v1/directory",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	directoryAPI.GET("/users", git_sync.UserDirectory)

	// AI 助手（未启用时 handler 返回 501;鉴权与业务 API 同强度）
	// 四件套对齐其余分组:审计统一取 X-Request-ID(缺了恒为空),
	// ai/config 与 /trace 的响应必须 no-store(可被中间层缓存),慢请求要有 Warn 日志。
	ai := r.Group("/api/v1/ai",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	ai.GET("/status", git_sync.AIStatus)
	// 会话执行轨迹(八问):进程内存态,重启即清;session_id 走 query。
	ai.GET("/trace", git_sync.AITrace)
	ai.POST("/chat", git_sync.AIChat)
	ai.GET("/config", git_sync.AIGetConfig)
	ai.POST("/config", git_sync.AIUpdateConfig)
	// 探测/列模型是**危险操作**:外部 backend 会执行请求体里的命令,
	// 且可能把已保存的模型密钥带到请求体给的 base_url ⇒ 仅 admin。
	ai.POST("/config/test", git_sync.AdminGuard(), git_sync.AITestConfig)
	// POST(不是 GET):api_key 走 **body** 而不是 query ——
	// query 会进浏览器历史 / Referer / 反向代理 access log ⇒ 密钥泄漏。
	ai.POST("/models", git_sync.AdminGuard(), git_sync.AIListModels)
	// 外部 agent 委派是异步的(确认后立刻返回任务 ID)⇒ 前端轮询取结果
	ai.GET("/delegate/:task_id", git_sync.AIDelegateStatus)
	// 会话取消(跨副本):cluster 形态信号落 PG,worker 安全点收场;
	// 写权限(取消=终止执行=动共享资源),单机形态 handler 返 501。
	ai.POST("/session/cancel", git_sync.WriteGuard(), git_sync.AICancelSession)

	// MCP Streamable HTTP：与 eino 工具**同表**(经 git_sync.MCPToolsRegistry
	// 惰性解析,与对话引擎同一份 tools.Registry —— 策略/委派任务板单源),
	// 供 Claude Code / Cursor 直连。
	mcpGroup := r.Group("/mcp",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	mcpGroup.GET("", mcp.Status(git_sync.MCPToolsRegistry()))
	mcpGroup.POST("", mcp.Handler(git_sync.MCPToolsRegistry()))

	// Git Smart HTTP 只读（配置 git_serve.enabled 后开启）
	if git_sync.GitServeEnabled() {
		base := git_sync.GitServeBasePath()
		if base == "" {
			if svc := git_sync.GetSyncService(); svc != nil && svc.BackupDir() != "" {
				base = svc.BackupDir() + "/git-serve"
			}
		}
		h := gitserve.Handler(gitserve.Options{BasePath: base, PublicRead: git_sync.GitServePublic()})
		if git_sync.GitServePublic() {
			r.Any("/git/*filepath", adaptor.HertzHandler(h))
		} else {
			r.Any("/git/*filepath", routergitsync.AuthMiddleware(), adaptor.HertzHandler(h))
		}
	}

	// 失败补偿与治理(鉴权 + 写操作 RBAC)
	// 四件套对齐其余分组(此前缺 requestid/NoStore/请求日志:
	// 约 70 条 ops 路由的审计 RequestID 恒为空)。
	ops := r.Group("/api/v1/ops",
		requestid.New(), git_sync.NoStore, routergitsync.RequestLogMiddleware(), routergitsync.AuthMiddleware())
	ops.GET("/health-score", git_sync.HealthScore)
	ops.GET("/todo", git_sync.OpsTodo)
	ops.GET("/overview", git_sync.SyncOverview)
	ops.GET("/trends", git_sync.OpsTrends)
	ops.GET("/audit-report", git_sync.AuditReport)
	ops.GET("/audit-chain/verify", git_sync.VerifyAuditChain)
	ops.GET("/rbac", git_sync.GetRBAC)
	// E3 访问复核（季度 review）：仅全局 admin，只读。
	ops.GET("/access-review", git_sync.AdminGuard(), git_sync.AccessReview)
	// E3 审计统计（拒绝/失败/安全事件分布）：仅全局 admin，只读。
	ops.GET("/audit-stats", git_sync.AdminGuard(), git_sync.AuditStats)
	ops.GET("/templates", git_sync.ListTemplates)
	ops.POST("/templates", git_sync.WriteGuard(), git_sync.CreateTemplate)
	ops.POST("/templates/delete", git_sync.WriteGuard(), git_sync.DeleteTemplate)
	ops.POST("/templates/preview", git_sync.PreviewTemplate)
	ops.POST("/templates/apply", git_sync.AdminGuard(), git_sync.ApplyTemplate)
	ops.GET("/inventory", git_sync.RepoInventory)
	ops.POST("/deploy-key", git_sync.AdminGuard(), git_sync.GenerateDeployKey)
	ops.GET("/issues-export", git_sync.ExportIssues)
	ops.POST("/rebuild", git_sync.AdminGuard(), git_sync.RebuildRepo)
	ops.POST("/migration", git_sync.AdminGuard(), git_sync.ExportGitHubMigration)
	ops.POST("/sync-platform", git_sync.WriteGuard(), git_sync.SyncPlatformFiltered)
	ops.POST("/resolve-org-target", git_sync.ResolveOrgTarget)
	ops.POST("/import-public-org", git_sync.WriteGuard(), git_sync.ImportPublicOrg)
	ops.POST("/push-backup", git_sync.WriteGuard(), git_sync.PushBackup)
	ops.GET("/repo-files", git_sync.RepoFiles)
	ops.GET("/bundles", git_sync.ListBundles)
	// P3 治理:对账 / 恢复点 / 策略即代码
	ops.GET("/reconcile", git_sync.ReconcileTask)
	ops.GET("/reconcile/results", git_sync.ReconcileResults)
	ops.GET("/recovery-points", git_sync.RecoveryPoints)
	ops.GET("/policies/export", git_sync.ExportPolicies)
	ops.POST("/policies/apply", git_sync.WriteGuard(), git_sync.ApplyPolicies)
	ops.POST("/metadata-migrate", git_sync.WriteGuard(), git_sync.MetadataMigrate)
	ops.GET("/bundles/verify", git_sync.VerifyBundle)
	ops.POST("/bundles/restore", git_sync.AdminGuard(), git_sync.RestoreBundle)
	ops.GET("/diagnose", git_sync.DiagnoseRun)
	ops.POST("/retry", git_sync.WriteGuard(), git_sync.RetryRun)
	ops.POST("/retry-batch", git_sync.WriteGuard(), git_sync.BatchRetryFailed)

	// P0 灾备闭环:DR 演练 / 完整性证明 / RPO-RTO
	ops.POST("/dr-drill", git_sync.WriteGuard(), git_sync.RunDRDrill)
	ops.GET("/dr-drill/history", git_sync.DrillHistory)
	// DR Dashboard 与演练计划(core #58 契约,壳层 #55)。
	ops.GET("/dr-dashboard", git_sync.DRDashboard)
	ops.GET("/dr-schedules", git_sync.ListDrillSchedules)
	ops.POST("/dr-schedules", git_sync.WriteGuard(), git_sync.UpsertDrillSchedule)
	ops.POST("/dr-schedules/delete", git_sync.WriteGuard(), git_sync.DeleteDrillSchedule)
	ops.POST("/dr-schedules/set-enabled", git_sync.WriteGuard(), git_sync.SetDrillScheduleEnabled)
	// 统一策略引擎管理面(#61):读 admin/写 admin(RBAC 把关入口,策略管条件)。
	ops.GET("/policy-scopes", git_sync.ListPolicyScopes)
	ops.POST("/policy-scopes", git_sync.WriteGuard(), git_sync.UpsertPolicyScope)
	ops.POST("/policy-scopes/delete", git_sync.WriteGuard(), git_sync.DeletePolicyScope)
	ops.GET("/policy-evaluations", git_sync.ListPolicyEvaluations)
	ops.POST("/policy-preview", git_sync.PreviewPolicy)
	// 投递闭环运维面(#63)。
	ops.GET("/deliveries/health", git_sync.DeliveryHealth)
	ops.POST("/deliveries/reset-exhausted", git_sync.WriteGuard(), git_sync.ResetExhaustedDeliveries)
	// 运行尝试历史(#64;core ListRunAttempts 透出)。
	ops.GET("/run-attempts", git_sync.RunAttempts)
	// 按任务聚合的尝试历史(TD-9;core ListTaskAttempts,作业清理后仍可查)。
	ops.GET("/task-attempts", git_sync.TaskAttempts)
	// 分发组(壳层 #54;core 数据层 v0.67.0)。
	dist := ops.Group("/distribution")
	dist.GET("", git_sync.ListDistributionGroups)
	dist.POST("", git_sync.WriteGuard(), git_sync.CreateDistributionGroup)
	dist.GET("/status", git_sync.GetDistributionGroupStatus)
	dist.POST("/delete", git_sync.WriteGuard(), git_sync.DeleteDistributionGroup)
	dist.POST("/target", git_sync.WriteGuard(), git_sync.AddDistributionTarget)
	ops.GET("/dr-drill/export", git_sync.ExportDrillHistory)
	ops.GET("/dr-drill/chain/verify", git_sync.VerifyDrillChain)
	ops.POST("/backup-manifest", git_sync.WriteGuard(), git_sync.BuildBackupManifest)
	ops.GET("/backup-manifest/verify", git_sync.VerifyBackupManifest)
	ops.GET("/rpo", git_sync.RPOReport)

	// P1 元数据资产:issues/PR/releases 快照 + source archive + Release 附件 + gists
	ops.POST("/metadata-backup", git_sync.WriteGuard(), git_sync.MetadataBackup)
	ops.GET("/metadata-backups", git_sync.ListMetadataBackups)
	ops.POST("/metadata-restore", git_sync.AdminGuard(), git_sync.MetadataRestore)
	ops.POST("/gists-backup", git_sync.WriteGuard(), git_sync.BackupGists)

	// P3 生命周期:自动发现 / 漂移检测 / 冷备清理
	ops.POST("/auto-discover", git_sync.WriteGuard(), git_sync.AutoDiscover)
	ops.POST("/drift", git_sync.DetectDrift)
	ops.POST("/backup-cleanup", git_sync.AdminGuard(), git_sync.CleanupBackups)
	ops.POST("/org-mirror", git_sync.AdminGuard(), git_sync.OrgMirror)
	ops.POST("/import-starred", git_sync.WriteGuard(), git_sync.ImportStarred)
	ops.GET("/force-push-approvals", git_sync.ListForcePushApprovals)
	ops.POST("/force-push-approvals", git_sync.WriteGuard(), git_sync.RequestForcePushApproval)
	ops.POST("/force-push-approvals/approve", git_sync.AdminGuard(), git_sync.ApproveForcePush)
	ops.POST("/force-push-approvals/revoke", git_sync.AdminGuard(), git_sync.RevokeForcePush)

	// Swagger API 文档(公开,无需鉴权)
	r.GET("/swagger/", swagger.SwaggerUI)
	r.GET("/swagger/index.html", swagger.SwaggerUI)
	r.GET("/swagger/openapi.json", swagger.OpenAPISpec)
}
