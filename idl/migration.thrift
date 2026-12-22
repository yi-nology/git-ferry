// 仓库搬迁双写 M1 IDL:DTO 仅用于 OpenAPI 契约(handler 走 custom router 手写绑定,
// 与 projects 同模式)。路径必须与 biz/router/custom.go 注册一致(contract gate 双向校验)。

struct MigrationCampaignInfo {
    1: i64 id (api.json="id")
    2: i64 projectId (api.json="project_id")
    3: string key (api.json="key")
    4: string name (api.json="name")
    5: string description (api.json="description")
    6: i64 sourcePlatformId (api.json="source_platform_id")
    7: i64 targetPlatformId (api.json="target_platform_id")
    8: string phase (api.json="phase")
    9: string policy (api.json="policy")
    10: string createdBy (api.json="created_by")
    11: string startedAt (api.json="started_at")
    12: string completedAt (api.json="completed_at")
    13: string createdAt (api.json="created_at")
    14: string updatedAt (api.json="updated_at")
}

struct ListMigrationsReq {
    1: optional i64 projectId (api.query="project_id")
    2: optional i32 offset (api.query="offset")
    3: optional i32 limit (api.query="limit")
}

struct ListMigrationsResp {
    1: list<MigrationCampaignInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct GetMigrationReq {
    1: i64 id (api.query="id")
}

struct GetMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct CreateMigrationReq {
    1: optional i64 projectId (api.json="project_id")
    2: string name (api.json="name")
    3: string description (api.json="description")
    4: i64 sourcePlatformId (api.json="source_platform_id")
    5: i64 targetPlatformId (api.json="target_platform_id")
    6: list<string> metadataTypes (api.json="metadata_types")
    7: string seedStrategy (api.json="seed_strategy")
    8: string callbackUrl (api.json="callback_url")
}

struct CreateMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct UpdateMigrationReq {
    1: i64 id (api.json="id")
    2: string name (api.json="name")
    3: string description (api.json="description")
}

struct UpdateMigrationResp {
    1: MigrationCampaignInfo campaign (api.json="campaign")
}

struct AddMigrationRepoReq {
    1: i64 campaignId (api.json="campaign_id")
    2: string sourceRepoKey (api.json="source_repo_key")
    3: string targetOwner (api.json="target_owner")
    4: string targetName (api.json="target_name")
}

struct AddMigrationRepoResp {
    1: i64 id (api.json="id")
    2: string state (api.json="state")
    3: string targetRepoKey (api.json="target_repo_key")
}

struct MigrationParityCheckInfo {
    1: string category (api.json="category")
    2: string key (api.json="key")
    3: string status (api.json="status")
    4: string detail (api.json="detail")
}

struct MigrationParityReportInfo {
    1: string generatedAt (api.json="generated_at")
    2: bool stale (api.json="stale")
    3: bool passed (api.json="passed")
    4: list<MigrationParityCheckInfo> checks (api.json="checks")
    5: list<string> blocking (api.json="blocking")
    6: list<string> warnings (api.json="warnings")
    7: list<string> unsupported (api.json="unsupported")
}

struct PrepareMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct PrepareMigrationRepoInfo {
    1: i64 repoId (api.json="repo_id")
    2: string sourceRepoKey (api.json="source_repo_key")
    3: string targetRepoKey (api.json="target_repo_key")
    4: string seedTaskKey (api.json="seed_task_key")
    5: bool seeded (api.json="seeded")
    6: string error (api.json="error")
}

struct PrepareMigrationResp {
    1: i64 campaignId (api.json="campaign_id")
    2: bool passed (api.json="passed")
    3: list<PrepareMigrationRepoInfo> repos (api.json="repos")
}

struct VerifyMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct VerifyMigrationResp {
    1: string generatedAt (api.json="generated_at")
    2: bool stale (api.json="stale")
    3: bool passed (api.json="passed")
    4: list<MigrationParityCheckInfo> checks (api.json="checks")
    5: list<string> blocking (api.json="blocking")
    6: list<string> warnings (api.json="warnings")
    7: list<string> unsupported (api.json="unsupported")
}

struct CutoverMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
}

struct CutoverMigrationRepoInfo {
    1: i64 repoId (api.json="repo_id")
    2: string sourceRepoKey (api.json="source_repo_key")
    3: string targetRepoKey (api.json="target_repo_key")
    4: bool frozen (api.json="frozen")
    5: MigrationParityReportInfo parity (api.json="parity")
    6: bool targetWritable (api.json="target_writable")
    7: string error (api.json="error")
}

struct CutoverMigrationResp {
    1: i64 campaignId (api.json="campaign_id")
    2: bool completed (api.json="completed")
    3: list<CutoverMigrationRepoInfo> repos (api.json="repos")
}

struct RollbackMigrationReq {
    1: i64 campaignId (api.json="campaign_id")
    2: string reason (api.json="reason")
}

struct RollbackMigrationResp {
    1: bool success (api.json="success")
}

struct ListMigrationRunsReq {
    1: i64 campaignId (api.query="campaign_id")
    2: optional i64 repoId (api.query="repo_id")
    3: optional i32 offset (api.query="offset")
    4: optional i32 limit (api.query="limit")
}

struct MigrationRunInfo {
    1: i64 id (api.json="id")
    2: i64 campaignId (api.json="campaign_id")
    3: i64 repoId (api.json="repo_id")
    4: string kind (api.json="kind")
    5: string trigger (api.json="trigger")
    6: string status (api.json="status")
    7: string summary (api.json="summary")
    8: string error (api.json="error")
    9: i64 durationMs (api.json="duration_ms")
    10: string startedAt (api.json="started_at")
    11: string finishedAt (api.json="finished_at")
    12: string createdAt (api.json="created_at")
    13: string updatedAt (api.json="updated_at")
}

struct ListMigrationRunsResp {
    1: list<MigrationRunInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct GetMigrationParityReq {
    1: i64 repoId (api.query="repo_id")
}

struct GetMigrationParityResp {
    1: string generatedAt (api.json="generated_at")
    2: bool stale (api.json="stale")
    3: bool passed (api.json="passed")
    4: list<MigrationParityCheckInfo> checks (api.json="checks")
    5: list<string> blocking (api.json="blocking")
    6: list<string> warnings (api.json="warnings")
    7: list<string> unsupported (api.json="unsupported")
}

struct ListMigrationReposReq {
    1: i64 campaignId (api.query="campaign_id")
}

struct MigrationRepoInfo {
    1: i64 id (api.json="id")
    2: i64 campaignId (api.json="campaign_id")
    3: string sourceRepoKey (api.json="source_repo_key")
    4: string targetRepoKey (api.json="target_repo_key")
    5: string targetOwner (api.json="target_owner")
    6: string targetName (api.json="target_name")
    7: string state (api.json="state")
    8: string syncTaskKey (api.json="sync_task_key")
    9: string wikiSyncTaskKey (api.json="wiki_sync_task_key")
    10: i64 sourceWebhookId (api.json="source_webhook_id")
    11: string seedStrategyUsed (api.json="seed_strategy_used")
    12: string metadataWatermark (api.json="metadata_watermark")
    13: i64 eventWatermark (api.json="event_watermark")
    14: string parity (api.json="parity")
    15: string parityCheckedAt (api.json="parity_checked_at")
    16: bool targetWritable (api.json="target_writable")
    17: string sourceFrozenAt (api.json="source_frozen_at")
    18: string lastError (api.json="last_error")
    19: string createdAt (api.json="created_at")
    20: string updatedAt (api.json="updated_at")
}

struct ListMigrationReposResp {
    1: list<MigrationRepoInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct ListMigrationWaiversReq {
    1: i64 repoId (api.query="repo_id")
}

struct MigrationWaiverInfo {
    1: i64 id (api.json="id")
    2: i64 campaignId (api.json="campaign_id")
    3: i64 repoId (api.json="repo_id")
    4: string category (api.json="category")
    5: string key (api.json="key")
    6: string reason (api.json="reason")
    7: string waivedBy (api.json="waived_by")
    8: string createdAt (api.json="created_at")
}

struct ListMigrationWaiversResp {
    1: list<MigrationWaiverInfo> list (api.json="list")
    2: i64 total (api.json="total")
}

struct AddMigrationWaiverReq {
    1: i64 repoId (api.json="repo_id")
    2: string category (api.json="category")
    3: string key (api.json="key")
    4: string reason (api.json="reason")
}

struct AddMigrationWaiverResp {
    1: MigrationWaiverInfo waiver (api.json="waiver")
}

struct DeleteMigrationWaiverReq {
    1: i64 repoId (api.json="repo_id")
    2: string category (api.json="category")
    3: string key (api.json="key")
}

struct DeleteMigrationWaiverResp {
    1: bool success (api.json="success")
}

service MigrationService {
    ListMigrationsResp ListMigrations(1: ListMigrationsReq req) (api.get="/api/v1/migrations")
    GetMigrationResp GetMigration(1: GetMigrationReq req) (api.get="/api/v1/migration")
    CreateMigrationResp CreateMigration(1: CreateMigrationReq req) (api.post="/api/v1/migration/create")
    UpdateMigrationResp UpdateMigration(1: UpdateMigrationReq req) (api.post="/api/v1/migration/update")
    AddMigrationRepoResp AddMigrationRepo(1: AddMigrationRepoReq req) (api.post="/api/v1/migration/repo/add")
    PrepareMigrationResp PrepareMigration(1: PrepareMigrationReq req) (api.post="/api/v1/migration/prepare")
    VerifyMigrationResp VerifyMigration(1: VerifyMigrationReq req) (api.post="/api/v1/migration/verify")
    CutoverMigrationResp CutoverMigration(1: CutoverMigrationReq req) (api.post="/api/v1/migration/cutover")
    RollbackMigrationResp RollbackMigration(1: RollbackMigrationReq req) (api.post="/api/v1/migration/rollback")
    ListMigrationRunsResp ListMigrationRuns(1: ListMigrationRunsReq req) (api.get="/api/v1/migration/runs")
    GetMigrationParityResp GetMigrationParity(1: GetMigrationParityReq req) (api.get="/api/v1/migration/parity")
    ListMigrationReposResp ListMigrationRepos(1: ListMigrationReposReq req) (api.get="/api/v1/migration/repos")
    ListMigrationWaiversResp ListMigrationWaivers(1: ListMigrationWaiversReq req) (api.get="/api/v1/migration/waivers")
    AddMigrationWaiverResp AddMigrationWaiver(1: AddMigrationWaiverReq req) (api.post="/api/v1/migration/waiver")
    DeleteMigrationWaiverResp DeleteMigrationWaiver(1: DeleteMigrationWaiverReq req) (api.post="/api/v1/migration/waiver/delete")
}
