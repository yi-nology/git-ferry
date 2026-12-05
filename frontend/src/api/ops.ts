import http from './http'

/** 健康维度（Scorecards 风格） */
export interface HealthDimension {
  name: 'reliability' | 'freshness' | 'schedule' | 'safety' | 'completeness' | string
  weight: number
  score: number
  reason?: string
  detail?: string[]
  action?: string
}

/** 健康评分单项 */
export interface HealthScoreItem {
  key: string
  name: string
  score: number
  level: 'gold' | 'silver' | 'bronze' | 'basic'
  issues?: string[]
  actions?: string[]
  action_items?: OpsTodoAction[]
  dimensions?: HealthDimension[]
}

export interface HealthScoreData {
  items: HealthScoreItem[]
  total: number
  attention?: HealthScoreItem[]
  summary?: {
    levels?: Record<string, number>
    below_silver?: number
    top_actions?: string[]
  }
  generated_at?: string
}

/** 统一待办动作（可复制命令） */
export interface OpsTodoAction {
  kind: 'cli' | 'manual' | string
  dimension?: string
  priority?: number
  title: string
  command?: string
  danger?: boolean
  reason?: string
}

export interface OpsTodoItem {
  id: string
  kind: 'health' | 'orphan' | 'rpo' | 'drift' | string
  priority: number // 1=紧急
  task_key?: string
  repo_key?: string
  title: string
  reason?: string
  actions?: OpsTodoAction[]
}

export interface OpsTodoData {
  items: OpsTodoItem[]
  total: number
  by_kind?: Record<string, number>
  generated_at?: string
}

/** 仓库资产盘点项 */
export interface InventoryItem {
  repo_key: string
  repo_name: string
  platform?: string
  status?: string
  has_task: boolean
  task_keys?: string[]
  last_run_status?: string
  last_run_at?: string
  coverage: 'covered' | 'no_task' | 'stale' | 'failing'
}

export interface InventoryData {
  items: InventoryItem[]
  total: number
  covered: number
  orphan_repos: number
  failing: number
}

/** 同步策略模板 */
export interface SyncTemplate {
  id: string
  name: string
  description?: string
  /** 继承的基础模板 ID（Renovate preset 模式） */
  extends?: string
  match?: Record<string, string[]>
  spec: {
    cron?: string
    source_branch?: string
    target_branch?: string
    enabled?: boolean
    timeout_seconds?: number
    retry_max?: number
  }
  tags?: string[]
  created_at?: string
  updated_at?: string
}

export interface TemplateListData {
  items: SyncTemplate[]
}

export interface TemplateApplyResult {
  template: SyncTemplate
  effective_spec?: SyncTemplate['spec']
  extends_chain?: string[]
  changed: Array<{ key: string; name: string; before: Record<string, unknown>; after: Record<string, unknown> }>
  total: number
  dry_run: boolean
}

export interface OverviewData {
  repo_count: number
  tasks_by_status: Record<string, number>
  recent_failed: Array<{
    run_id: number
    task_key: string
    error_msg: string
    err_type: string
    end_at: string
  }>
  health: Record<string, string>
  generated_at: string
}

export interface DeployKeyResult {
  private_key_pem: string
  public_key: string
  fingerprint: string
  comment: string
  note?: string
}

export interface BundleInfo {
  name: string
  path: string
  size: number
  mod_time: string
  valid?: boolean
  ref_specs?: string[]
}

// ===== DR Dashboard / 分发组类型(#55 / #54) =====
export interface ProtectionCoverage {
  enabled_tasks: number
  total_tasks: number
  percent: number
}
export interface RestoreVerification {
  has_drill: boolean
  last_drill_at?: string
  last_success: boolean
  last_duration_ms: number
  measured_rto_human?: string
  chain_valid: boolean
  chain_detail?: string
  drill_count: number
}
// 注:载荷直接来自 core model.DrillSchedule,camelCase(json tag 为 taskKey 等)。
export interface DrillScheduleInfo {
  id: number
  taskKey: string
  cron: string
  enabled: boolean
  nextFireAt?: string
  lastRunAt?: string
  lastStatus: string
  lastError?: string
}
export interface RPOReportInfo {
  generated: string
  overall_rpo_human?: string
  worst_task?: string
  violations: number
  metrics: { task_key: string; last_backup_at?: string; rpo_human: string; rpo_violated: boolean }[]
}
export interface DRDashboard {
  generated: string
  protection_coverage: ProtectionCoverage
  rpo?: RPOReportInfo
  last_successful_backup?: string
  backup_age_seconds: number
  restore_verification: RestoreVerification
  schedules: DrillScheduleInfo[]
}
export interface DistributionTargetSpec {
  target_repo_key: string
  enabled: boolean
}
export interface DistributionGroup {
  id: number
  name: string
  source_repo_key: string
  source_branch: string
  target_branch: string
  sync_mode: string
  cron: string
  description?: string
}
export interface DistributionMemberStatus {
  task_key: string
  target_repo_key: string
  target_platform?: string
  enabled: boolean
  last_status: string
  last_run_at?: string
  drift_status?: string
}
export interface DistributionGroupStatus {
  group: DistributionGroup
  members: DistributionMemberStatus[]
  healthy: number
  degraded: number
  disabled: number
  unrun: number
  total_runs: number
  success_rate: number
  updated_at: string
}
export interface DistributionGroupSummary {
  group: DistributionGroup
  member_keys: string[]
  healthy: number
  members: number
}
export interface DistributionGroupCreateResult {
  group: DistributionGroup
  members: { key: string; target_repo_key: string }[]
  skipped: number
}

// ===== 策略引擎/投递闭环/尝试历史类型(#61 #63 #64) =====
export interface PolicyRule {
  action: string
  effect: 'allow' | 'deny' | 'require_approval'
  reason?: string
}
export interface PolicyScope {
  id: number
  scope: string
  version: number
  enabled: boolean
  rulesJson: string
  updatedBy?: string
  updatedAt?: string
}
export interface PolicyEvaluation {
  id: number
  domain: string
  action: string
  taskKey?: string
  platformKey?: string
  operator?: string
  decision: string
  reason: string
  chainJson?: string
  createdAt?: string
}
export interface PolicyEvaluationResult {
  decision: string
  reason: string
  chain: { scope: string; version: number; action?: string; effect?: string; matched: boolean }[]
}
export interface DeliveryHealth {
  pending: number
  exhausted: number
  stalled: number
}
export interface RunAttempt {
  id: number
  jobId: number
  attemptNo: number
  workerId: string
  startedAt: string
  finishedAt?: string
  result: string
  note?: string
}

/** 访问复核（E3）：用户 × 全局角色 × 项目角色 × 活跃 Key。 */
export interface AccessReviewUser {
  id: number
  username: string
  display_name: string
  status: string
  source: string
  global_role: string
  projects?: Record<string, string>
  active_api_keys: number
  last_login_at?: string
}
export interface AccessReviewProject {
  id: number
  key: string
  name: string
  status: string
}
export interface AccessReviewGrant {
  id: number
  project_id: number
  subject_type: string
  subject_id: number
  role: string
}
export interface AccessReviewSummary {
  users: number
  active_users: number
  global_admins: number
  project_grants: number
  projects: number
  active_api_keys: number
  users_without_explicit_role: number
}
export interface AccessReviewReport {
  generated_at: string
  total_users: number
  truncated: boolean
  summary: AccessReviewSummary
  users: AccessReviewUser[]
  projects: AccessReviewProject[]
  grants: AccessReviewGrant[]
}

/** 审计统计（E3）：拒绝/失败/安全事件聚合。 */
export interface AuditCount {
  key: string
  count: number
}
export interface AuditStatsSummary {
  total: number
  denied: number
  failed: number
  login_failures: number
  csrf_denied: number
  security_events: number
  distinct_actors: number
  distinct_deniers: number
}
export interface AuditStatsReport {
  generated_at: string
  window_days: number
  since: string
  actor: string
  scanned: number
  total: number
  truncated: boolean
  summary: AuditStatsSummary
  by_action: AuditCount[]
  by_resource: AuditCount[]
  by_status: AuditCount[]
  top_actors: AuditCount[]
  denied_by_actor: AuditCount[]
  denied_by_project: AuditCount[]
  daily_denials: Array<{ date: string; count: number }>
}

/** 强推审批（E3 职责分离）。 */
export interface ForcePushApproval {
  id: string
  task_key: string
  branch: string
  reason?: string
  requested_by?: string
  created_at: string
  approved: boolean
  approved_by?: string
  approved_at?: string
  target_ref?: string
  consumed_at?: string
  revoked_at?: string
  revoked_by?: string
}

export const opsApi = {
  overview: () => http.get<unknown, OverviewData>('/ops/overview'),
  opsTodo: () => http.get<unknown, OpsTodoData>('/ops/todo'),
  healthScore: (limit?: number, opts?: { withDrift?: boolean }) =>
    http.get<unknown, HealthScoreData>('/ops/health-score', {
      params: { limit, with_drift: opts?.withDrift ? 1 : undefined },
    }),
  inventory: () => http.get<unknown, InventoryData>('/ops/inventory'),
  listTemplates: () => http.get<unknown, TemplateListData>('/ops/templates'),
  createTemplate: (data: Partial<SyncTemplate>) =>
    http.post<unknown, SyncTemplate>('/ops/templates', data),
  deleteTemplate: (id: string) =>
    http.post<unknown, { success: boolean }>('/ops/templates/delete', null, { params: { id } }),
  previewTemplate: (template_id: string) =>
    http.post<unknown, { matched: Array<{ key: string; name: string }>; total: number }>(
      '/ops/templates/preview', { template_id },
    ),
  applyTemplate: (template_id: string, dry_run = true) =>
    http.post<unknown, TemplateApplyResult>('/ops/templates/apply', { template_id, dry_run }),
  retryRun: (run_id: number) =>
    http.post<unknown, { success: boolean; task_key: string }>('/ops/retry', { run_id }),
  retryBatch: (limit?: number, task_key?: string) =>
    http.post<unknown, { retried: Array<{ run_id: number; task_key: string }>; skipped: number; candidate: number }>(
      '/ops/retry-batch', { limit, task_key },
    ),
  generateDeployKey: (comment: string) =>
    http.post<unknown, DeployKeyResult>('/ops/deploy-key', { comment }),
  listBundles: (task_key?: string) =>
    http.get<unknown, { items: BundleInfo[]; total: number; backup_dir: string }>('/ops/bundles', { params: { task_key } }),
  verifyBundle: (name: string) =>
    http.get<unknown, BundleInfo>('/ops/bundles/verify', { params: { name } }),
  restoreBundle: (name: string, dest_dir: string) =>
    http.post<unknown, { success: boolean; dest: string }>('/ops/bundles/restore', { name, dest_dir }),
  diagnoseRun: (run_id: number) =>
    http.get<unknown, Record<string, unknown>>('/ops/diagnose', { params: { run_id } }),
  auditReport: (params?: { format?: 'json' | 'csv'; limit?: number; action?: string }) =>
    http.get<unknown, { items: unknown[]; total: number }>('/ops/audit-report', { params }),

  // P0 灾备闭环
  runDRDrill: (name?: string, all = false, max = 5) =>
    http.post<unknown, { mode: string; reports: DrillReport[]; summary?: Record<string, unknown> }>(
      '/ops/dr-drill', { name, all, max },
    ),
  drillHistory: (limit = 20) =>
    http.get<unknown, { items: DrillHistoryEntry[]; total: number }>('/ops/dr-drill/history', { params: { limit } }),
  exportDrillHistory: async (format: 'json' | 'csv' = 'json', limit = 100): Promise<Blob> => {
    const resp = await http.get(`/ops/dr-drill/export`, {
      params: { format, limit },
      responseType: 'blob',
    })
    return resp as unknown as Blob
  },
  verifyDrillChain: () =>
    http.get<unknown, { ok: boolean; checked: number; broken: string }>('/ops/dr-drill/chain/verify'),
  buildBackupManifest: () =>
    http.post<unknown, BackupManifest>('/ops/backup-manifest', {}),
  verifyBackupManifest: () =>
    http.get<unknown, ManifestVerifyResult>('/ops/backup-manifest/verify'),
  rpoReport: (maxSeconds = 0) =>
    http.get<unknown, RPOReport>('/ops/rpo', { params: { max_seconds: maxSeconds } }),

  // ===== DR Dashboard / 演练计划(#55;core DRDashboard 契约) =====
  drDashboard: (maxSeconds = 0) =>
    http.get<unknown, DRDashboard>('/ops/dr-dashboard', { params: { max_seconds: maxSeconds } }),
  listDrillSchedules: () =>
    http.get<unknown, DrillScheduleInfo[]>('/ops/dr-schedules'),
  upsertDrillSchedule: (taskKey: string, cron: string) =>
    http.post<unknown, { status: string }>('/ops/dr-schedules', { task_key: taskKey, cron }),
  deleteDrillSchedule: (taskKey: string) =>
    http.post<unknown, { status: string }>('/ops/dr-schedules/delete', { task_key: taskKey }),

  // ===== 分发组(#54) =====
  listDistributionGroups: () =>
    http.get<unknown, DistributionGroupSummary[]>('/distribution'),
  createDistributionGroup: (body: {
    name: string
    description?: string
    source_repo_key: string
    source_branch?: string
    target_branch?: string
    sync_mode?: string
    cron?: string
    targets: { target_repo_key: string; enabled: boolean }[]
  }) => http.post<unknown, DistributionGroupCreateResult>('/distribution', body),
  distributionGroupStatus: (name: string) =>
    http.get<unknown, DistributionGroupStatus>('/distribution/status', { params: { name } }),
  deleteDistributionGroup: (name: string) =>
    http.post<unknown, { status: string; unbound: number }>('/distribution/delete', { name }),
  addDistributionTarget: (name: string, targetRepoKey: string, enabled = true) =>
    http.post<unknown, unknown>('/distribution/target', {
      name, target_repo_key: targetRepoKey, enabled,
    }),

  // ===== 演练计划启停(#64) =====
  setDrillScheduleEnabled: (taskKey: string, enabled: boolean) =>
    http.post<unknown, { status: string }>('/ops/dr-schedules/set-enabled', { task_key: taskKey, enabled }),

  // ===== 统一策略引擎管理面(#61) =====
  listPolicyScopes: () =>
    http.get<unknown, PolicyScope[]>('/ops/policy-scopes'),
  upsertPolicyScope: (scope: string, rules: { action: string; effect: string; reason?: string }[]) =>
    http.post<unknown, { scope: string; version: number }>('/ops/policy-scopes', { scope, rules }),
  deletePolicyScope: (scope: string) =>
    http.post<unknown, { status: string }>('/ops/policy-scopes/delete', { scope }),
  listPolicyEvaluations: (domain = '', decision = '', limit = 100) =>
    http.get<unknown, PolicyEvaluation[]>('/ops/policy-evaluations', { params: { domain, decision, limit } }),
  previewPolicy: (domain: string, action: string, taskKey = '', platformKey = '') =>
    http.post<unknown, PolicyEvaluationResult>('/ops/policy-preview', {
      domain, action, task_key: taskKey, platform_key: platformKey,
    }),

  // ===== 投递闭环运维(#63) =====
  deliveriesHealth: () =>
    http.get<unknown, DeliveryHealth>('/ops/deliveries/health'),
  resetExhaustedDeliveries: () =>
    http.post<unknown, { status: string; reset: number }>('/ops/deliveries/reset-exhausted', {}),

  // ===== 运行尝试历史(#64;core ListRunAttempts) =====
  runAttempts: (runId: number) =>
    http.get<unknown, RunAttempt[]>('/ops/run-attempts', { params: { run_id: runId } }),

  // P1 元数据资产
  metadataBackup: (repo_key: string, opts?: { with_archives?: boolean; with_assets?: boolean; with_gists?: boolean }) =>
    http.post<unknown, MetadataSnapshot>('/ops/metadata-backup', { repo_key, ...opts }),
  listMetadataBackups: (repo_key?: string) =>
    http.get<unknown, { items: MetadataSnapshot[]; total: number }>('/ops/metadata-backups', { params: { repo_key } }),
  metadataRestore: (body: {
    repo_key: string
    snapshot_dir?: string
    kinds?: string[]
    dry_run?: boolean
    overwrite?: boolean
    target_owner?: string
    target_repo?: string
  }) => http.post<unknown, MetadataRestoreResult>('/ops/metadata-restore', body),
  backupGists: (platform_key: string, max_gists = 200) =>
    http.post<unknown, { platform_key: string; count: number; dir: string; warnings?: string[] }>(
      '/ops/gists-backup', { platform_key, max_gists },
    ),

  // P3 生命周期
  autoDiscover: (platform_key: string, import_new = false) =>
    http.post<unknown, DiscoveryReport>('/ops/auto-discover', { platform_key, import_new }),
  detectDrift: (task_keys?: string[]) =>
    http.post<unknown, DriftReport>('/ops/drift', { task_keys }),
  cleanupBackups: () =>
    http.post<unknown, { removed: number; legal_hold: boolean }>('/ops/backup-cleanup', { confirm: 'yes' }),

  // P4 治理
  verifyAuditChain: () =>
    http.get<unknown, { ok: boolean; checked: number; broken_at?: number; message: string }>('/ops/audit-chain/verify'),
  rbac: () =>
    http.get<unknown, { role: string; user: string; permissions: Record<string, boolean> }>('/ops/rbac'),
  /** 访问复核报告（E3，仅全局 admin）。 */
  accessReview: (limit = 500) =>
    http.get<unknown, AccessReviewReport>('/ops/access-review', { params: { limit } }),
  /** 审计统计（E3，仅全局 admin）。 */
  auditStats: (params?: { days?: number; actor?: string; limit?: number }) =>
    http.get<unknown, AuditStatsReport>('/ops/audit-stats', { params }),
  /** 审计 CSV 导出（拒绝事件默认 action=authz.deny）。 */
  exportAuditCSV: (action?: string, limit = 2000): Promise<Blob> =>
    http.get('/ops/audit-report', { params: { format: 'csv', action, limit }, responseType: 'blob' }),

  /** 强推审批列表。 */
  forcePushApprovals: () =>
    http.get<unknown, { items: ForcePushApproval[]; total: number; pending: number }>('/ops/force-push-approvals'),
  /** 发起强推审批（需全局写角色）。 */
  requestForcePush: (body: { task_key: string; branch: string; reason?: string; target_ref?: string }) =>
    http.post<unknown, ForcePushApproval>('/ops/force-push-approvals', body),
  /** 批准强推（仅全局 admin；申请人自批 403）。 */
  approveForcePush: (id: string) =>
    http.post<unknown, { approved: boolean; id: string }>('/ops/force-push-approvals/approve', { id }),
  /** 撤销/驳回强推放行（仅全局 admin）。 */
  revokeForcePush: (id: string) =>
    http.post<unknown, { revoked: boolean; id: string }>('/ops/force-push-approvals/revoke', { id }),
}

/** DR 演练报告 */
export interface DrillReport {
  bundle_name: string
  started_at: string
  finished_at: string
  duration_ms: number
  success: boolean
  ref_specs?: string[]
  restored_refs?: string[]
  missing_refs?: string[]
  extra_refs?: string[]
  fsck_ok: boolean
  fsck_output?: string
  commit_count: number
  est_rto: string
  bundle_size: number
  errors?: string[]
}

export interface DrillHistoryEntry {
  report: DrillReport
  prev_hash: string
  hash: string
}

export interface BackupManifest {
  version: number
  generated: string
  backup_dir: string
  entry_count: number
  total_size: number
  merkle_root: string
  entries: Array<{ name: string; size: number; sha256: string; mod_time: string; leaf_hash: string }>
}

export interface ManifestVerifyResult {
  ok: boolean
  merkle_root: string
  stored_root?: string
  checked_count: number
  missing_files?: string[]
  hash_mismatch?: string[]
  extra_files?: string[]
  message: string
}

export interface RPOMetric {
  task_key: string
  latest_bundle: string
  last_backup_at: string
  bundle_count: number
  total_size: number
  rpo_seconds: number
  rpo_human: string
  rpo_violated: boolean
  est_rto: string
}

export interface RPOReport {
  generated: string
  backup_dir: string
  rpo_max_seconds: number
  overall_rpo_seconds: number
  overall_rpo_human: string
  worst_task: string
  violations: number
  metrics: RPOMetric[]
}

export interface MetadataSnapshot {
  repo_key: string
  platform: string
  owner: string
  repo: string
  created_at: string
  dir: string
  counts: Record<string, number>
  files: string[]
  archives?: string[]
  warnings?: string[]
}

export interface MetadataRestoreResult {
  snapshot_dir: string
  target: string
  stats: Record<string, { planned: number; created: number; skipped: number; failed: number }>
  warnings?: string[]
  dry_run: boolean
  started_at?: string
  finished_at?: string
}

export interface DiscoveryReport {
  platform_key: string
  scanned_at: string
  found: number
  existing: number
  new_repos: string[]
  imported: number
  warnings?: string[]
}

export interface DriftItem {
  task_key: string
  repo_key: string
  branch: string
  local_ref: string
  remote_ref?: string
  drifted: boolean
  local_ahead: number
  remote_ahead: number
  message: string
}

export interface DriftReport {
  generated: string
  checked: number
  drifted: number
  items: DriftItem[]
  warnings?: string[]
}


// ===== P3 治理:对账 / 恢复点 / 策略即代码 =====

/** 对账结果(单任务查询) */
export interface ReconcileResult {
  task_key: string
  source_branch: string
  target_branch: string
  source_sha: string
  target_sha: string
  status: 'in_sync' | 'drift' | 'source_missing' | 'target_missing' | string
  source_ahead: number
  target_ahead: number
  message: string
  checked_at: string
}

/** 对账结果记录(列表,每任务最新) */
export interface ReconcileRecord {
  task_key: string
  status: string
  source_sha: string
  target_sha: string
  source_ahead: number
  target_ahead: number
  message: string
  checked_at: string
}

/** 恢复点(冷备可检索条目) */
export interface RecoveryPoint {
  id: number
  task_key: string
  file_name: string
  format: string
  source_sha: string
  size_bytes: number
  created_at: string
}

/** 策略回放结果 */
export interface ApplyPoliciesResult {
  created: number
  updated: number
  errors?: string[]
}

export const governanceApi = {
  /** 单任务跨平台对账(纯平台 API 只读) */
  reconcile: (taskKey: string) =>
    http.get<unknown, ReconcileResult>('/ops/reconcile', { params: { task_key: taskKey } }),

  /** 对账结果列表(默认只列漂移;all=true 列全部) */
  reconcileResults: (all = false) =>
    http.get<unknown, { items: ReconcileRecord[]; total: number }>('/ops/reconcile/results', {
      params: all ? { all: '1' } : {},
    }),

  /** 恢复点索引(最新优先,文件已轮转的惰性清理) */
  recoveryPoints: (taskKey: string, limit = 20) =>
    http.get<unknown, { items: RecoveryPoint[]; total: number }>('/ops/recovery-points', {
      params: { task_key: taskKey, limit },
    }),

  /** 任务策略导出(确定性 JSON,可进 git 走 PR) */
  exportPolicies: async (): Promise<string> => {
    const resp = await http.get('/ops/policies/export', { responseType: 'text' })
    return typeof resp === 'string' ? resp : JSON.stringify(resp, null, 2)
  },

  /** 策略回放(单任务失败不中断,完整报告) */
  applyPolicies: (doc: string) =>
    http.post<unknown, ApplyPoliciesResult>('/ops/policies/apply', doc, {
      headers: { 'Content-Type': 'application/json' },
    }),
}


/** 元数据迁移报告(SDK 2B Ensure* 幂等收敛) */
export interface MetadataMigrateReport {
  sourceIssues: number
  sourcePrs: number
  createdIssues: number
  createdComments: number
  createdPrs: number
  updatedIssues?: number
  unchangedIssues?: number
  /** 目标平台无 draft 写面而降级创建的 PR 数(SDK #160,core v0.49.0+) */
  draftDegraded?: number
  closedIssues?: number
  closedPrs?: number
  dryRun: boolean
  dryRunPlanned?: string[]
  errors?: string[]
  notes?: string[]
}

export const metadataApi = {
  /**
   * 元数据迁移(Issue/PR 抽取+写入)。
   * dry_run=true 只盘点不写;幂等收敛:目标已有同标题不重复创建。
   */
  migrate: (body: {
    task_key: string
    issues?: boolean
    comments?: boolean
    prs?: boolean
    dry_run?: boolean
    limit?: number
  }) => http.post<unknown, MetadataMigrateReport>('/ops/metadata-migrate', body),
}
