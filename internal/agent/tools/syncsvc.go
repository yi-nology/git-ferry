// Package tools 把 corebridge 能力包装为 eino 工具。
// 所有列表类工具每页硬上限 20 条,控制 token 用量;凭据字段永不进入工具输出。
// 依赖方向:tools → corebridge;会话能力经 SessionScope 接口注入,tools 不感知 agent 包。
package tools

import (
	"context"
	"encoding/json"
	"github.com/oekit/pkg/errors"

	coremigration "github.com/yi-nology/git-ferry-core/migration"
	coremodel "github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	sdkmodel "github.com/yi-nology/go-git-platform/model"
)

// pageLimit 工具返回列表的单页上限。
const pageLimit = 20

// SyncService 工具所需的 Service 能力子集(*corebridge.Service 天然满足)。
// 定义窄接口便于单测 mock,也避免 tools 依赖 corebridge 具体构造。
type SyncService interface {
	ListReposWithFilter(ctx context.Context, offset, limit int, filter *corebridge.RepoFilter) ([]*corebridge.Repo, int64, error)
	CountRepos() (int64, error)
	GetRepo(ctx context.Context, key string) (*corebridge.Repo, error)
	ListBranches(ctx context.Context, repoKey string) ([]string, error)
	TestConnection(ctx context.Context, repoKey string) (*coremodel.TestConnectionResult, error)

	ListTasks(ctx context.Context, repoKey string, offset, limit int) ([]*corebridge.SyncTask, int64, error)
	GetTask(ctx context.Context, key string) (*corebridge.SyncTask, error)
	ListHistory(ctx context.Context, taskKey string, offset, limit int) ([]*corebridge.SyncRun, int64, error)
	// GetSyncRunByID 按 run_id 精确取一条（taskKey 为空 = 全局）。
	GetSyncRunByID(ctx context.Context, taskKey string, runID uint) (*corebridge.SyncRun, error)

	ListPlatforms(ctx context.Context) ([]*corebridge.Platform, error)
	TestPlatformConnection(ctx context.Context, key string) (*sdkmodel.TestConnectionResult, error)

	ListRules(ctx context.Context, repoKey string) ([]*corebridge.WebhookRule, error)

	CountTasksByStatus() (map[string]int64, error)
	HealthCheck() map[string]string
	RunTaskWithTrigger(ctx context.Context, taskKey, trigger string, webhookEventID *uint) error
	// RunTaskAsync 异步受理一次同步:nil=已受理,分钟级执行不占调用方,
	// 结果见执行历史。AI 工具必须走它 —— SSE 链路上代理 60s 一刀切,
	// 同步执行会被 ctx 级联取消掐断在半途(HTTP 侧 RunTask 同款理由)。
	RunTaskAsync(taskKey, trigger string, webhookEventID *uint) error

	// 历史同步(histsync):**通道优先** —— 配置在通道里,执行按 channel id 进行。
	// 与镜像中心的身份镜像模式并存,语义不同。
	ListHistoryChannels(ctx context.Context, offset, limit int) ([]*corebridge.HistoryChannelDTO, int64, error)
	// GetHistoryChannel / GetHistoryTarget 供项目作用域鉴权解析资源归属。
	GetHistoryChannel(ctx context.Context, id uint) (*corebridge.HistoryChannelDTO, error)
	GetHistoryTarget(ctx context.Context, id uint) (*coremodel.HistoryTarget, error)
	// GetProject 供项目归档写冻结检查。
	GetProject(ctx context.Context, id uint) (*corebridge.Project, error)
	HistoryPlan(ctx context.Context, channelID uint) (*corebridge.HistoryPlanDTO, error)
	HistoryResolve(ctx context.Context, channelID uint) (*corebridge.HistoryPlanDTO, error)
	ListHistoryRuns(ctx context.Context, channelID uint, offset, limit int) ([]*corebridge.HistoryRunDTO, int64, error)
	VerifyHistoryChannelChain(ctx context.Context, channelID uint) (*corebridge.HistoryChainResult, error)
	ListHistoryOverrides(ctx context.Context, channelID uint) ([]*corebridge.HistoryOverrideDTO, error)
	SetHistoryOverride(ctx context.Context, channelID uint, in corebridge.HistoryOverrideInput) (*corebridge.HistoryOverrideDTO, error)
	HistoryPreview(ctx context.Context, channelID uint) (*corebridge.PreviewReport, error)
	HistorySync(ctx context.Context, opts corebridge.HistorySyncOptions) (*corebridge.HistorySyncReport, error)
	RotateHistoryTargetCredential(ctx context.Context, id uint, in corebridge.HistoryCredentialInput) (*corebridge.HistoryTargetDTO, error)

	// P0-P5:灾备 / RPO / 漂移 / 审计链
	RPOReport(maxSeconds int64) (*corebridge.RPOReport, error)
	VerifyBackupManifest() (*corebridge.ManifestVerifyResult, error)
	DetectDrift(ctx context.Context, taskKeys []string) (*corebridge.DriftReport, error)
	VerifyAuditChain() (*corebridge.AuditChainResult, error)
	RunDRDrill(ctx context.Context, name string) (*corebridge.DrillReport, error)
	BatchDRDrill(ctx context.Context, names []string, max int) ([]*corebridge.DrillReport, map[string]any, error)
	BackupDir() string

	// 仓库搬迁双写(migration):活动/仓库对/阶段动作/一致性/豁免。
	ListMigrationCampaigns(ctx context.Context, projectID uint, offset, limit int) ([]*corebridge.MigrationCampaign, int64, error)
	GetMigrationCampaign(ctx context.Context, id uint) (*corebridge.MigrationCampaign, error)
	CreateMigrationCampaign(ctx context.Context, req *coremodel.CreateMigrationCampaignRequest) (*corebridge.MigrationCampaign, error)
	AddMigrationRepo(ctx context.Context, campaignID uint, req *coremodel.AddMigrationRepoRequest) (*corebridge.MigrationRepo, error)
	ListMigrationRepos(ctx context.Context, campaignID uint) ([]*corebridge.MigrationRepo, error)
	GetMigrationRepo(ctx context.Context, repoID uint) (*corebridge.MigrationRepo, error)
	ListMigrationRuns(ctx context.Context, campaignID, repoID uint, offset, limit int) ([]*coremodel.MigrationRun, int64, error)
	PrepareMigration(ctx context.Context, campaignID uint) (*coremigration.PrepareReport, error)
	VerifyMigration(ctx context.Context, campaignID uint) (*coremigration.ParityReport, error)
	CutoverMigration(ctx context.Context, campaignID uint) (*coremigration.CutoverReport, error)
	RollbackMigration(ctx context.Context, campaignID uint, reason string) error
	GetMigrationParity(ctx context.Context, repoID uint) (*coremigration.ParityReport, error)
	ListMigrationWaivers(ctx context.Context, repoID uint) ([]*corebridge.MigrationWaiver, error)
	AddMigrationWaiver(ctx context.Context, repoID uint, category, key, reason, waivedBy string) (*corebridge.MigrationWaiver, error)
}

// 编译期断言:corebridge.Service 必须满足 SyncService,签名漂移立即暴露。
var _ SyncService = (*corebridge.Service)(nil)

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func pageBounds(page int) int {
	if page < 1 {
		page = 1
	}
	return (page - 1) * pageLimit
}

func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"内部错误: 结果序列化失败"}`
	}
	return string(b)
}

// errJSON 构造工具错误负载。用 json.Marshal 而非 Sprintf 拼字符串,
// 避免 err 内含引号/换行时破坏 JSON 结构(工具输出会被模型当 JSON 解析)。
func errJSON(prefix string, err error) string {
	msg := prefix
	if err != nil {
		msg = prefix + ": " + err.Error()
	}
	return marshalJSON(map[string]any{"error": msg})
}

// msgJSON 构造 {found:false,...} 一类的说明性负载。
func msgJSON(kv map[string]any) string {
	return marshalJSON(kv)
}

// toolFailure 记录一路数据源/一次查询的失败(哪里、哪个任务、什么错)。
//
// 存在的意义:工具层以前把子查询的失败**直接丢掉** ⇒ 报告里那一段数据
// 整段消失,而输出看起来跟"本来就没有"一模一样 ⇒ 报告与事实相反。
// 有了它,失败必须出现在输出里。
type toolFailure struct {
	Source  string `json:"source"`
	TaskKey string `json:"task_key,omitempty"`
	Error   string `json:"error"`
}

// historyQueryError 表示"**查询失败**"而不是"没找到"。
//
// 区别很重要:两者对外的说法完全相反 ——
// "查不到"⇒ 不能断言它不存在;"确实没有"⇒ 才是真的没有。
type historyQueryError struct{ msg string }

func (e *historyQueryError) Error() string { return e.msg }

// parseToolPayload 解析子工具的 JSON 负载,并**识别错误信封**。
//
// 为什么必须有这个函数:子工具(getSyncHealth / getRepoInventory)失败时
// 返回的是 errJSON(...) —— 一个 `{"error": "..."}` 的 JSON,而
// **Go error 恒为 nil**(errJSON 把错误编码进 JSON 后就 return nil)。
//
// ⇒ 只看 Go error 的写法**永远发现不了失败**:
//
//	json.Unmarshal 那个 {"error":...} 不会报错(字段对不上就当没这个字段),
//	结果结构体的 Items 是空的 ⇒ 子系统一挂,对应的待办**整段消失**,
//	而调用方看到的只是一个"没有待办"的正常列表 ⇒ 报告与事实相反。
//
// 这个函数把两种失败都变成 Go error:
//   - 负载里带 "error" 字段 ⇒ 返回该错误(子工具的业务失败)
//   - 负载根本不是合法 JSON ⇒ 返回解析错误(子工具的结构变了)
func parseToolPayload(raw string, out any) error {
	var probe struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return errors.Wrap(err, "结果解析失败")
	}
	if probe.Error != "" {
		return errors.New(probe.Error)
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return errors.Wrap(err, "结果解析失败")
	}
	return nil
}
