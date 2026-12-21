package corebridge

import (
	synccore "github.com/yi-nology/git-ferry-core"
	"github.com/yi-nology/git-ferry-core/executor"
	"github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry-core/pkg/deploykey"
	"github.com/yi-nology/git-ferry-core/repository"
	coreservice "github.com/yi-nology/git-ferry-core/service"
	"github.com/yi-nology/go-git-platform/auth/credential"
	sdkprov "github.com/yi-nology/go-git-platform/provider"
	"gorm.io/gorm"
)

// ===== 入口 =====

type (
	Service        = synccore.Service
	Config         = synccore.Config
	WebhookPayload = synccore.WebhookPayload
)

func LoadConfig(path string) (*Config, error) { return synccore.LoadConfig(path) }
func NewService(cfg *Config, opts ...Option) (*Service, error) {
	return synccore.NewService(cfg, opts...)
}

// ===== 装配期依赖注入（见 core service/options.go） =====

type Option = coreservice.Option

func WithDB(db *gorm.DB) Option { return coreservice.WithDB(db) }

func WithProviderHooks(h *sdkprov.Hooks) Option { return coreservice.WithProviderHooks(h) }

func WithForcePushApprover(a executor.ForcePushApprover) Option {
	return coreservice.WithForcePushApprover(a)
}

// ===== 领域模型（handler DTO 转换 / 审计等） =====

type (
	Repo               = model.Repo
	Platform           = model.Platform
	SyncTask           = model.SyncTask
	SyncRun            = model.SyncRun
	SyncRunStep        = model.SyncRunStep
	WebhookRule        = model.WebhookRule
	WebhookEvent       = model.WebhookEvent
	OperationLog       = model.OperationLog
	CreateRepoRequest  = model.CreateRepoRequest
	UpdateRepoRequest  = model.UpdateRepoRequest
	CreateTaskRequest  = model.CreateTaskRequest
	UpdateTaskRequest  = model.UpdateTaskRequest
	PreviewSyncRequest = model.PreviewSyncRequest
	PreviewSyncResult  = model.PreviewSyncResult
	CreateRuleRequest  = model.CreateRuleRequest
	UpdateRuleRequest  = model.UpdateRuleRequest
)

// ===== E1 身份与会话类型（壳层 handler 不直接 import core 内部包） =====

type (
	User            = model.User
	RoleBinding     = model.RoleBinding
	AuthSession     = model.AuthSession
	APIKey          = model.APIKey
	AuthService     = coreservice.AuthService
	CreateUserInput = coreservice.CreateUserInput
	UpdateUserInput = coreservice.UpdateUserInput
	UserFilter      = repository.UserFilter
)

// ===== E2 项目作用域类型 =====

type (
	Project            = model.Project
	Group              = model.Group
	GroupMember        = model.GroupMember
	ProjectService     = coreservice.ProjectService
	CreateProjectInput = coreservice.CreateProjectInput
	UpdateProjectInput = coreservice.UpdateProjectInput
	GroupInput         = coreservice.GroupInput
)

// DefaultProjectID 新建资源未指定项目时的默认归属。
const DefaultProjectID = model.DefaultProjectID

// 项目状态（归档后冻结写操作）。
const (
	ProjectStatusActive   = model.ProjectStatusActive
	ProjectStatusArchived = model.ProjectStatusArchived
)

func GeneratePassword() (string, error) { return coreservice.GeneratePassword() }

const StatusSuccess = model.StatusSuccess

// 触发来源常量(手动触发路径使用)
const TriggerManual = model.TriggerManual

// TriggerAutoRetry 失败自动补偿触发源(core 重试链的界定符,
// 触发源字符串=链的界定符,禁止散落字面量)。
const TriggerAutoRetry = model.TriggerAutoRetry

// ===== P3 治理能力的类型透出(对账/恢复点/策略回放) =====
type (
	ReconcileResult         = model.ReconcileResult
	ReconcileDrift          = coreservice.ReconcileDrift
	MetadataMigrateOptions  = coreservice.MetadataMigrateOptions
	MetadataMigrateReport   = coreservice.MetadataMigrateReport
	ReconcileRecord         = model.ReconcileRecord
	RecoveryPoint           = model.RecoveryPoint
	ApplyTaskPoliciesResult = coreservice.ApplyTaskPoliciesResult
)

// RebuildTrigger 全量重建触发器:core 会在拿到执行权后清空工作目录,
// 强制从源重新克隆(见 git-ferry-core service/rebuild.go)。
const RebuildTrigger = model.TriggerRebuild

// 平台常量 / 工具（平台管理 handler 使用）
const (
	PlatformTypeGitHub   = model.PlatformTypeGitHub
	PlatformTypeCustom   = model.PlatformTypeCustom
	PlatformStatusActive = model.PlatformStatusActive
	PlatformStatusError  = model.PlatformStatusError
)

// ValidPlatformType 检查平台类型是否合法(SDK 注册表 + 扩展白名单)。
func ValidPlatformType(t string) bool { return model.ValidPlatformType(t) }

func GetAPIURL(platformType, instanceURL string) string {
	return model.GetAPIURL(platformType, instanceURL)
}

// ===== Repository 过滤器 / 分页 =====

type (
	RepoFilter           = repository.RepoFilter
	RepoImportFilter     = coreservice.RepoImportFilter
	OperationLogFilter   = repository.OperationLogFilter
	AutoDiscoverOptions  = coreservice.AutoDiscoverOptions
	DiscoveryReport      = coreservice.DiscoveryReport
	DriftReport          = coreservice.DriftReport
	AuditChainResult     = coreservice.AuditChainResult
	DriftItem            = coreservice.DriftItem
	ForcePushPolicy      = coreservice.ForcePushPolicy
	RPOReport            = coreservice.RPOReport
	RPOMetric            = coreservice.RPOMetric
	BackupManifest       = coreservice.BackupManifest
	ManifestVerifyResult = coreservice.ManifestVerifyResult
	DrillReport          = coreservice.DrillReport
	// DR 演练周期化与恢复就绪度(core #58,壳层 DR Dashboard #55 契约)。
	DRDashboardMetrics  = coreservice.DRDashboardMetrics
	ProtectionCoverage  = coreservice.ProtectionCoverage
	RestoreVerification = coreservice.RestoreVerification
	DrillSchedule       = model.DrillSchedule
	DrillFailure        = coreservice.DrillFailure
	RPOViolation        = coreservice.RPOViolation
	// 分发组(core #54 数据层,壳层 #54 契约)。
	DistributionGroup              = model.DistributionGroup
	DistributionGroupStatus        = model.DistributionGroupStatus
	DistributionMemberStatus       = model.DistributionMemberStatus
	DistributionTargetSpec         = model.DistributionTargetSpec
	CreateDistributionGroupRequest = coreservice.CreateDistributionGroupRequest
	// 统一策略引擎管理面(#61;core #60 类型)。
	PolicySubject          = coreservice.PolicySubject
	PolicyRule             = model.PolicyRule
	PolicySet              = model.PolicySet
	PolicyEvaluation       = model.PolicyEvaluation
	PolicyEvaluationResult = coreservice.PolicyEvaluationResult
)

func DefaultPagination(offset, limit int) repository.Pagination {
	return repository.DefaultPagination(offset, limit)
}

// ===== 业务错误 =====

var (
	// ErrNotFound Repository 层「查无此条」哨兵（run/审批/恢复点等无领域
	// 包装的实体）；有领域哨兵的类型优先用对应 ErrXxxNotFound。
	ErrNotFound               = repository.ErrNotFound
	ErrRepoNotFound           = coreservice.ErrRepoNotFound
	ErrTaskNotFound           = coreservice.ErrTaskNotFound
	ErrRuleNotFound           = coreservice.ErrRuleNotFound
	ErrPlatformNotFound       = coreservice.ErrPlatformNotFound
	ErrTargetPlatformNotFound = coreservice.ErrTargetPlatformNotFound
	ErrMetadataValidation     = coreservice.ErrMetadataValidation
	// ErrBackupDisabled 冷备未启用(没配 sync.backup_dir)—— 壳层据此回可读提示。
	// 策略决策哨兵(#60;统一策略引擎的三态,HTTP 语义 403/423 由壳层映射)。
	ErrPolicyDenied           = coreservice.ErrPolicyDenied
	ErrPolicyApprovalRequired = coreservice.ErrPolicyApprovalRequired
	ErrBackupDisabled         = coreservice.ErrBackupDisabled
)

// 错误到传输层的分类契约（壳 response.FromError 据此选状态码）。
type ErrorClass = coreservice.ErrorClass

const (
	ErrorClassNotFound    = coreservice.ErrorClassNotFound
	ErrorClassConflict    = coreservice.ErrorClassConflict
	ErrorClassValidation  = coreservice.ErrorClassValidation
	ErrorClassAuth        = coreservice.ErrorClassAuth
	ErrorClassRateLimited = coreservice.ErrorClassRateLimited
	ErrorClassUnavailable = coreservice.ErrorClassUnavailable
	ErrorClassInternal    = coreservice.ErrorClassInternal
)

func Classify(err error) ErrorClass { return coreservice.Classify(err) }

// ===== 元数据备份/回灌引擎（core service 下沉，壳 handler 经此取类型） =====

type (
	MetadataBackupOptions = coreservice.MetadataBackupOptions
	MetadataBackupResult  = coreservice.MetadataBackupResult
	MetadataSnapshot      = coreservice.MetadataSnapshot
	MetadataBackupInfo    = coreservice.MetadataBackupInfo
	RestoreRequest        = coreservice.RestoreRequest
	RestoreResult         = coreservice.RestoreResult
	RestoreKindStat       = coreservice.RestoreKindStat
	VerifyReport          = coreservice.VerifyReport
)

// ===== org 映射（org_import / org_mirror 共用 core 唯一实现） =====

type (
	OrgMapStrategy = coreservice.OrgMapStrategy
	OrgMapOptions  = coreservice.OrgMapOptions
	OrgMapResult   = coreservice.OrgMapResult
)

const (
	OrgMapPreserve = coreservice.OrgMapPreserve
	OrgMapSingle   = coreservice.OrgMapSingle
	OrgMapFlat     = coreservice.OrgMapFlat
	OrgMapMixed    = coreservice.OrgMapMixed
)

func ParseOrgMapStrategy(s string) (OrgMapStrategy, error) { return coreservice.ParseStrategy(s) }

// ResolveOrgTarget 目标 owner/repo 映射（OrgMapOptions 较大，按指针传）。
func ResolveOrgTarget(sourceOwner, sourceRepo string, o *OrgMapOptions) (OrgMapResult, error) {
	return coreservice.ResolveOrgTarget(sourceOwner, sourceRepo, *o)
}

// ===== 运行完成事件 / 失败自动补偿（core events.go + retry_policy.go） =====

type (
	RunEvent        = coreservice.RunEvent
	AutoRetryPolicy = coreservice.AutoRetryPolicy
	RetryDecision   = coreservice.Decision
	RetryTracker    = coreservice.RetryTracker
)

func NewRetryTracker(maxKeep int) *RetryTracker { return coreservice.NewRetryTracker(maxKeep) }

// ===== 部署密钥（core pkg/deploykey） =====

// GenerateDeployKey 生成镜像部署用 Ed25519 密钥对（私钥仅返回一次，不落库）。
func GenerateDeployKey(comment string) (*credential.DeployKey, error) {
	return deploykey.Generate(comment)
}

// ===== 组织导入 / 组织镜像编排（core orgbulk_service） =====

type (
	PublicOrgImportRequest = coreservice.PublicOrgImportRequest
	PublicOrgImportResult  = coreservice.PublicOrgImportResult
	OrgRepoItem            = coreservice.OrgRepoItem
	BulkMirrorRequest      = coreservice.BulkMirrorRequest
	BulkMirrorResult       = coreservice.BulkMirrorResult
	BulkMirrorItem         = coreservice.BulkMirrorItem
)

// ===== 仓库搬迁双写 M1（core migration 模型） =====

type (
	MigrationCampaign = model.MigrationCampaign
	MigrationRepo     = model.MigrationRepo
	MigrationWaiver   = model.MigrationWaiver
	MigrationPolicy   = model.MigrationPolicy
)
