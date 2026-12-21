import http from './http'

// ===== 类型（与 core model / handler JSON 字段一致，均为 snake_case） =====

export type MigrationPhase =
  | 'prepare'
  | 'dual_write'
  | 'verifying'
  | 'cutover'
  | 'completed'
  | 'rolled_back'
  | 'failed'
  | string

export interface MigrationPolicy {
  metadata_types?: string[]
  seed_strategy?: string
  propagate_deletes?: boolean
  sweep_interval_sec?: number
  force_push_policy?: string
  allow_waivers?: boolean
  member_map?: Record<string, string>
  callback_url?: string
}

export interface MigrationCampaign {
  id: number
  project_id: number
  key: string
  name: string
  description: string
  source_platform_id: number
  target_platform_id: number
  phase: MigrationPhase
  /** core 存储的 MigrationPolicy JSON 字符串 */
  policy: string
  created_by: string
  started_at?: string | null
  completed_at?: string | null
  created_at: string
  updated_at: string
}

export interface MigrationRepo {
  id: number
  campaign_id: number
  source_repo_key: string
  target_repo_key: string
  target_owner: string
  target_name: string
  /** pending 或复用 MigrationPhase* */
  state: string
  sync_task_key: string
  wiki_sync_task_key?: string
  source_webhook_id: number
  seed_strategy_used?: string
  metadata_watermark?: string
  event_watermark?: number
  /** 最近一次 ParityReport JSON 字符串 */
  parity: string
  parity_checked_at?: string | null
  target_writable: boolean
  source_frozen_at?: string | null
  last_error: string
  created_at: string
  updated_at: string
}

export interface MigrationRun {
  id: number
  campaign_id: number
  repo_id: number
  kind: string
  trigger: string
  status: string
  summary: string
  error: string
  started_at?: string | null
  finished_at?: string | null
  duration_ms: number
  created_at: string
  updated_at: string
}

export interface ParityCheck {
  category: string
  key: string
  /** pass / fail / warn / skip */
  status: string
  detail?: string
}

export interface ParityReport {
  generated_at: string
  stale: boolean
  passed: boolean
  checks: ParityCheck[]
  blocking?: string[]
  warnings?: string[]
  unsupported?: string[]
}

export interface MigrationWaiver {
  id: number
  campaign_id: number
  repo_id: number
  category: string
  key: string
  reason: string
  waived_by: string
  created_at: string
}

export interface PrepareRepoReport {
  repo_id: number
  source_repo_key: string
  target_repo_key: string
  seed_task_key?: string
  seeded: boolean
  error?: string
}

export interface PrepareReport {
  campaign_id: number
  passed: boolean
  repos: PrepareRepoReport[]
}

export interface CutoverRepoReport {
  repo_id: number
  source_repo_key: string
  target_repo_key: string
  frozen: boolean
  parity?: ParityReport
  target_writable: boolean
  error?: string
}

export interface CutoverReport {
  campaign_id: number
  completed: boolean
  repos: CutoverRepoReport[]
}

export interface CreateMigrationInput {
  project_id?: number
  name: string
  description?: string
  source_platform_id: number
  target_platform_id: number
  metadata_types?: string[]
  seed_strategy?: string
  callback_url?: string
}

export interface UpdateMigrationInput {
  id: number
  name: string
  description: string
}

export interface AddMigrationRepoInput {
  campaign_id: number
  source_repo_key: string
  target_owner: string
  target_name: string
}

export interface AddMigrationRepoResult {
  id: number
  state: string
  target_repo_key: string
}

export interface AddMigrationWaiverInput {
  repo_id: number
  category: string
  key: string
  reason: string
}

export interface DeleteMigrationWaiverInput {
  repo_id: number
  category: string
  key: string
}

// ===== API =====

// prepare / verify / cutover 为长操作，单独放宽超时（全局 http 默认 30s）
const LONG_OP_CONFIG = { timeout: 180000 }

export const migrationApi = {
  list: (params?: { project_id?: number; offset?: number; limit?: number }) =>
    http.get<unknown, { list: MigrationCampaign[]; total: number }>('/migrations', { params }),

  get: (id: number) =>
    http.get<unknown, { campaign: MigrationCampaign }>('/migration', { params: { id } }),

  create: (data: CreateMigrationInput) =>
    http.post<unknown, { campaign: MigrationCampaign }>('/migration/create', data),

  update: (data: UpdateMigrationInput) =>
    http.post<unknown, { campaign: MigrationCampaign }>('/migration/update', data),

  addRepo: (data: AddMigrationRepoInput) =>
    http.post<unknown, AddMigrationRepoResult>('/migration/repo/add', data),

  repos: (campaignId: number) =>
    http.get<unknown, { list: MigrationRepo[]; total: number }>('/migration/repos', {
      params: { campaign_id: campaignId },
    }),

  prepare: (campaignId: number) =>
    http.post<unknown, PrepareReport>('/migration/prepare', { campaign_id: campaignId }, LONG_OP_CONFIG),

  verify: (campaignId: number) =>
    http.post<unknown, ParityReport>('/migration/verify', { campaign_id: campaignId }, LONG_OP_CONFIG),

  cutover: (campaignId: number) =>
    http.post<unknown, CutoverReport>('/migration/cutover', { campaign_id: campaignId }, LONG_OP_CONFIG),

  rollback: (campaignId: number, reason: string) =>
    http.post<unknown, { success: boolean }>('/migration/rollback', {
      campaign_id: campaignId,
      reason,
    }),

  runs: (params: { campaign_id: number; repo_id?: number; offset?: number; limit?: number }) =>
    http.get<unknown, { list: MigrationRun[]; total: number }>('/migration/runs', { params }),

  parity: (repoId: number) =>
    http.get<unknown, ParityReport>('/migration/parity', { params: { repo_id: repoId } }),

  waivers: (repoId: number) =>
    http.get<unknown, { list: MigrationWaiver[]; total: number }>('/migration/waivers', {
      params: { repo_id: repoId },
    }),

  waiverAdd: (data: AddMigrationWaiverInput) =>
    http.post<unknown, { waiver: MigrationWaiver }>('/migration/waiver', data),

  waiverDelete: (data: DeleteMigrationWaiverInput) =>
    http.post<unknown, { success: boolean }>('/migration/waiver/delete', data),
}
