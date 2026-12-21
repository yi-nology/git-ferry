// Package toolstest 提供跨包共用的测试基建:SyncService mock 与脚本化假模型。
package toolstest

import (
	"context"
	"sync"

	coremigration "github.com/yi-nology/git-ferry-core/migration"
	coremodel "github.com/yi-nology/git-ferry-core/model"
	"github.com/yi-nology/git-ferry/internal/corebridge"
	sdkmodel "github.com/yi-nology/go-git-platform/model"
)

// Mock 可配置的 SyncService 假实现。
type Mock struct {
	Repos     []*corebridge.Repo
	RepoTotal int64
	RepoErr   error

	Tasks     []*corebridge.SyncTask
	TaskTotal int64
	// TaskErr 注入任务查询失败(健康维度会因此整段查不出来)。
	TaskErr error

	Runs     []*corebridge.SyncRun
	RunTotal int64
	// HistoryErr 注入历史查询失败。
	HistoryErr error
	// HistoryChannels / HistoryTargets 供项目作用域鉴权测试解析归属。
	HistoryChannels []*corebridge.HistoryChannelDTO
	HistoryTargets  []*coremodel.HistoryTarget
	// ArchivedProjects 标记归档项目（写冻结测试）。
	ArchivedProjects map[uint]bool

	Platforms []*corebridge.Platform
	Rules     []*corebridge.WebhookRule

	TaskStatus map[string]int64
	Health     map[string]string

	ConnResult  *coremodel.TestConnectionResult
	PlatConnRes *sdkmodel.TestConnectionResult

	RunTaskErr error

	// BackupDirPath 冷备目录（get_metadata_snapshots 用）
	BackupDirPath string

	// P0-P5 可注入结果
	RPO       *corebridge.RPOReport
	RPOErr    error
	Integrity *corebridge.ManifestVerifyResult
	Drift     *corebridge.DriftReport

	// HistoryRuns 历史同步执行记录(分页用)。
	HistoryRuns      []*corebridge.HistoryRunDTO
	HistoryRunsTotal int64
	// HistoryRunsOffset/HistoryRunsLimit 记录上次调用的分页参数,
	// 便于断言工具确实按页取数(而不是硬编码 50 条)。
	HistoryRunsOffset int
	HistoryRunsLimit  int

	// mu 保护在请求 goroutine 与测试 goroutine 间并发的字段。
	mu             sync.Mutex
	lastRunTaskKey string

	LastFilter *corebridge.RepoFilter

	// ===== 仓库搬迁双写(migration) =====
	MigrationCampaigns   []*corebridge.MigrationCampaign
	MigrationCampaignErr error
	MigrationRepos       []*corebridge.MigrationRepo
	MigrationRepoErr     error
	MigrationRuns        []*coremodel.MigrationRun
	MigrationRunsTotal   int64
	MigrationParity      *coremigration.ParityReport
	MigrationParityErr   error
	MigrationWaivers     []*corebridge.MigrationWaiver
	MigrationWaiverErr   error

	MigrationPrepareReport *coremigration.PrepareReport
	MigrationPrepareErr    error
	MigrationVerifyReport  *coremigration.ParityReport
	MigrationVerifyErr     error
	MigrationCutoverReport *coremigration.CutoverReport
	MigrationCutoverErr    error
	MigrationRollbackErr   error

	// 调用记录(测试断言用)。
	MigrationListProjectID    uint
	MigrationListOffset       int
	MigrationListLimit        int
	MigrationCreateReq        *coremodel.CreateMigrationCampaignRequest
	MigrationAddRepoReq       *coremodel.AddMigrationRepoRequest
	MigrationAddRepoCampaign  uint
	MigrationPrepareCalled    bool
	MigrationPrepareCampaign  uint
	MigrationVerifyCalled     bool
	MigrationVerifyCampaign   uint
	MigrationCutoverCalled    bool
	MigrationCutoverCampaign  uint
	MigrationRollbackCalled   bool
	MigrationRollbackCampaign uint
	MigrationRollbackReason   string
	MigrationParityRepoID     uint
	MigrationWaiverCalled     bool
	MigrationWaiverRepoID     uint
	MigrationWaiverCategory   string
	MigrationWaiverKey        string
	MigrationWaiverReason     string
	MigrationWaiverWaivedBy   string
}

func NewMock() *Mock {
	return &Mock{
		TaskStatus: map[string]int64{},
		Health:     map[string]string{"database": "ok"},
	}
}

func (m *Mock) ListReposWithFilter(_ context.Context, _, _ int, f *corebridge.RepoFilter) ([]*corebridge.Repo, int64, error) {
	m.LastFilter = f
	return m.Repos, m.RepoTotal, m.RepoErr
}

func (m *Mock) CountRepos() (int64, error) { return m.RepoTotal, m.RepoErr }

func (m *Mock) GetRepo(_ context.Context, key string) (*corebridge.Repo, error) {
	for _, r := range m.Repos {
		if r.Key == key {
			return r, nil
		}
	}
	return nil, corebridge.ErrRepoNotFound
}

func (m *Mock) ListBranches(context.Context, string) ([]string, error) {
	return []string{"main", "dev"}, nil
}

func (m *Mock) TestConnection(context.Context, string) (*coremodel.TestConnectionResult, error) {
	if m.ConnResult == nil {
		return &coremodel.TestConnectionResult{Success: true, Message: "ok"}, nil
	}
	return m.ConnResult, nil
}

func (m *Mock) ListTasks(context.Context, string, int, int) ([]*corebridge.SyncTask, int64, error) {
	if m.TaskErr != nil {
		return nil, 0, m.TaskErr
	}
	return m.Tasks, m.TaskTotal, nil
}

func (m *Mock) GetTask(_ context.Context, key string) (*corebridge.SyncTask, error) {
	for _, tk := range m.Tasks {
		if tk.Key == key {
			return tk, nil
		}
	}
	return nil, corebridge.ErrTaskNotFound
}

func (m *Mock) ListHistory(context.Context, string, int, int) ([]*corebridge.SyncRun, int64, error) {
	if m.HistoryErr != nil {
		return nil, 0, m.HistoryErr
	}
	return m.Runs, m.RunTotal, nil
}

func (m *Mock) GetSyncRunByID(_ context.Context, _ string, runID uint) (*corebridge.SyncRun, error) {
	if m.HistoryErr != nil {
		return nil, m.HistoryErr
	}
	for _, r := range m.Runs {
		if r.ID == runID {
			return r, nil
		}
	}
	return nil, corebridge.ErrNotFound
}

func (m *Mock) ListPlatforms(context.Context) ([]*corebridge.Platform, error) {
	return m.Platforms, nil
}

func (m *Mock) TestPlatformConnection(context.Context, string) (*sdkmodel.TestConnectionResult, error) {
	if m.PlatConnRes == nil {
		return &sdkmodel.TestConnectionResult{Connected: true, Message: "ok"}, nil
	}
	return m.PlatConnRes, nil
}

func (m *Mock) ListRules(context.Context, string) ([]*corebridge.WebhookRule, error) {
	return m.Rules, nil
}

func (m *Mock) CountTasksByStatus() (map[string]int64, error) { return m.TaskStatus, nil }

func (m *Mock) HealthCheck() map[string]string { return m.Health }

func (m *Mock) RunTaskWithTrigger(_ context.Context, taskKey, _ string, _ *uint) error {
	m.mu.Lock()
	m.lastRunTaskKey = taskKey
	m.mu.Unlock()
	return m.RunTaskErr
}

func (m *Mock) RunTaskAsync(taskKey, _ string, _ *uint) error {
	m.mu.Lock()
	m.lastRunTaskKey = taskKey
	m.mu.Unlock()
	return m.RunTaskErr
}

// RunTaskKey 返回最近一次触发同步的任务 key(-race 下并发安全)。
func (m *Mock) RunTaskKey() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastRunTaskKey
}

// ===== P0-P5:灾备 / RPO / 漂移 / 审计链 =====

func (m *Mock) RPOReport(int64) (*corebridge.RPOReport, error) {
	if m.RPOErr != nil {
		return nil, m.RPOErr
	}
	if m.RPO == nil {
		return &corebridge.RPOReport{Metrics: []corebridge.RPOMetric{}}, nil
	}
	return m.RPO, nil
}

func (m *Mock) VerifyBackupManifest() (*corebridge.ManifestVerifyResult, error) {
	if m.Integrity != nil {
		return m.Integrity, nil
	}
	return &corebridge.ManifestVerifyResult{OK: true, Message: "ok"}, nil
}

func (m *Mock) DetectDrift(context.Context, []string) (*corebridge.DriftReport, error) {
	if m.Drift != nil {
		return m.Drift, nil
	}
	return &corebridge.DriftReport{Items: []corebridge.DriftItem{}}, nil
}

func (m *Mock) VerifyAuditChain() (*corebridge.AuditChainResult, error) {
	return &corebridge.AuditChainResult{OK: true, Checked: 0, Message: "ok"}, nil
}

func (m *Mock) RunDRDrill(context.Context, string) (*corebridge.DrillReport, error) {
	return &corebridge.DrillReport{Success: true, EstRTO: "1s"}, nil
}

func (m *Mock) BatchDRDrill(context.Context, []string, int) ([]*corebridge.DrillReport, map[string]any, error) {
	return []*corebridge.DrillReport{{Success: true}},
		map[string]any{"total": 1, "success": 1, "failed": 0}, nil
}

func (m *Mock) BackupDir() string { return m.BackupDirPath }

// ===== 历史同步(histsync) =====

// ListHistoryChannels 返回假的历史同步通道列表。
func (m *Mock) ListHistoryChannels(_ context.Context, _, _ int) ([]*corebridge.HistoryChannelDTO, int64, error) {
	return []*corebridge.HistoryChannelDTO{}, 0, nil
}

// GetHistoryChannel 优先返回配置的通道，否则返回项目为 0（默认项目）的假通道。
func (m *Mock) GetHistoryChannel(_ context.Context, id uint) (*corebridge.HistoryChannelDTO, error) {
	for _, ch := range m.HistoryChannels {
		if ch.ID == id {
			return ch, nil
		}
	}
	return &corebridge.HistoryChannelDTO{ID: id}, nil
}

// GetHistoryTarget 优先返回配置的目标，否则返回 ChannelID=0 的假目标。
func (m *Mock) GetHistoryTarget(_ context.Context, id uint) (*coremodel.HistoryTarget, error) {
	for _, t := range m.HistoryTargets {
		if t.ID == id {
			return t, nil
		}
	}
	return &coremodel.HistoryTarget{ID: id}, nil
}

// GetProject 返回配置的项目状态（默认 active）。
func (m *Mock) GetProject(_ context.Context, id uint) (*corebridge.Project, error) {
	status := coremodel.ProjectStatusActive
	if m.ArchivedProjects[id] {
		status = coremodel.ProjectStatusArchived
	}
	return &corebridge.Project{ID: id, Status: status}, nil
}

// HistoryPlan 返回假的按通道计划。
func (m *Mock) HistoryPlan(_ context.Context, _ uint) (*corebridge.HistoryPlanDTO, error) {
	return &corebridge.HistoryPlanDTO{Summary: corebridge.HistorySummary{}}, nil
}

// HistoryResolve 返回假的按通道解法结果。
func (m *Mock) HistoryResolve(_ context.Context, _ uint) (*corebridge.HistoryPlanDTO, error) {
	return &corebridge.HistoryPlanDTO{Summary: corebridge.HistorySummary{}}, nil
}

// ListHistoryRuns 返回假的执行记录列表。
func (m *Mock) ListHistoryRuns(_ context.Context, _ uint, offset, limit int) ([]*corebridge.HistoryRunDTO, int64, error) {
	m.HistoryRunsOffset = offset
	m.HistoryRunsLimit = limit
	if m.HistoryRuns == nil {
		return []*corebridge.HistoryRunDTO{}, 0, nil
	}
	// 模拟真分页:按 offset/limit 切片,total 始终是全量条数。
	if offset > len(m.HistoryRuns) {
		offset = len(m.HistoryRuns)
	}
	end := len(m.HistoryRuns)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return m.HistoryRuns[offset:end], m.HistoryRunsTotal, nil
}

// VerifyHistoryChannelChain 返回假的链校验结果。
func (m *Mock) VerifyHistoryChannelChain(_ context.Context, _ uint) (*corebridge.HistoryChainResult, error) {
	return &corebridge.HistoryChainResult{OK: true, Message: "audit chain intact"}, nil
}

// ListHistoryOverrides 返回假的裁决列表。
func (m *Mock) ListHistoryOverrides(_ context.Context, _ uint) ([]*corebridge.HistoryOverrideDTO, error) {
	return []*corebridge.HistoryOverrideDTO{}, nil
}

// SetHistoryOverride 返回假的裁决写入结果。
func (m *Mock) SetHistoryOverride(_ context.Context, _ uint, in corebridge.HistoryOverrideInput) (*corebridge.HistoryOverrideDTO, error) { //nolint:gocritic // hugeParam: 签名由 SyncService 接口锁定,而该接口镜像 core 的 SetHistoryOverride(值类型)
	return &corebridge.HistoryOverrideDTO{Path: in.Path, Verdict: in.Verdict}, nil
}

// HistoryPreview 返回假的预检报告。
func (m *Mock) HistoryPreview(_ context.Context, _ uint) (*corebridge.PreviewReport, error) {
	return &corebridge.PreviewReport{ChannelID: 0}, nil
}

// HistorySync 返回假的一次同步结果。
//
// **Push / Preview 必须非 nil**:调用方会直接取 rep.Push.Heads / rep.Preview.Summary
// (空报告会空指针崩掉)。这正是之前 mock 返回空结构体时踩的坑。
func (m *Mock) HistorySync(_ context.Context, _ corebridge.HistorySyncOptions) (*corebridge.HistorySyncReport, error) {
	return &corebridge.HistorySyncReport{
		Preview: &corebridge.PreviewReport{},
		Apply:   &corebridge.HistoryRunDTO{},
		Push:    &corebridge.HistoryPushDTO{Heads: map[string]string{}},
	}, nil
}

// RotateHistoryTargetCredential 返回假的凭据轮换结果。
func (m *Mock) RotateHistoryTargetCredential(_ context.Context, _ uint, in corebridge.HistoryCredentialInput) (*corebridge.HistoryTargetDTO, error) {
	return &corebridge.HistoryTargetDTO{CredType: in.CredType, HasCredential: in.Credential != ""}, nil
}

// ===== 仓库搬迁双写(migration) =====

func (m *Mock) ListMigrationCampaigns(_ context.Context, projectID uint, offset, limit int) ([]*corebridge.MigrationCampaign, int64, error) {
	m.MigrationListProjectID = projectID
	m.MigrationListOffset = offset
	m.MigrationListLimit = limit
	if m.MigrationCampaignErr != nil {
		return nil, 0, m.MigrationCampaignErr
	}
	out := make([]*corebridge.MigrationCampaign, 0, len(m.MigrationCampaigns))
	for _, c := range m.MigrationCampaigns {
		if c == nil {
			continue
		}
		if projectID > 0 && c.ProjectID != projectID {
			continue
		}
		out = append(out, c)
	}
	total := int64(len(out))
	if offset > len(out) {
		offset = len(out)
	}
	end := len(out)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return out[offset:end], total, nil
}

func (m *Mock) GetMigrationCampaign(_ context.Context, id uint) (*corebridge.MigrationCampaign, error) {
	if m.MigrationCampaignErr != nil {
		return nil, m.MigrationCampaignErr
	}
	for _, c := range m.MigrationCampaigns {
		if c != nil && c.ID == id {
			return c, nil
		}
	}
	return nil, corebridge.ErrNotFound
}

func (m *Mock) CreateMigrationCampaign(_ context.Context, req *coremodel.CreateMigrationCampaignRequest) (*corebridge.MigrationCampaign, error) {
	if req == nil {
		req = &coremodel.CreateMigrationCampaignRequest{}
	}
	cp := *req
	m.MigrationCreateReq = &cp
	if m.MigrationCampaignErr != nil {
		return nil, m.MigrationCampaignErr
	}
	return &corebridge.MigrationCampaign{
		ID:               1,
		ProjectID:        cp.ProjectID,
		Key:              "mig-test",
		Name:             cp.Name,
		Description:      cp.Description,
		SourcePlatformID: cp.SourcePlatformID,
		TargetPlatformID: cp.TargetPlatformID,
		Phase:            coremodel.MigrationPhasePrepare,
	}, nil
}

func (m *Mock) AddMigrationRepo(_ context.Context, campaignID uint, req *coremodel.AddMigrationRepoRequest) (*corebridge.MigrationRepo, error) {
	if req == nil {
		req = &coremodel.AddMigrationRepoRequest{}
	}
	cp := *req
	m.MigrationAddRepoReq = &cp
	m.MigrationAddRepoCampaign = campaignID
	if m.MigrationRepoErr != nil {
		return nil, m.MigrationRepoErr
	}
	return &corebridge.MigrationRepo{
		ID:            1,
		CampaignID:    campaignID,
		SourceRepoKey: cp.SourceRepoKey,
		TargetOwner:   cp.TargetOwner,
		TargetName:    cp.TargetName,
		TargetRepoKey: cp.TargetOwner + "/" + cp.TargetName,
		State:         coremodel.MigrationRepoStatePending,
	}, nil
}

func (m *Mock) ListMigrationRepos(_ context.Context, campaignID uint) ([]*corebridge.MigrationRepo, error) {
	if m.MigrationRepoErr != nil {
		return nil, m.MigrationRepoErr
	}
	out := []*corebridge.MigrationRepo{}
	for _, mr := range m.MigrationRepos {
		if mr != nil && mr.CampaignID == campaignID {
			out = append(out, mr)
		}
	}
	return out, nil
}

func (m *Mock) GetMigrationRepo(_ context.Context, repoID uint) (*corebridge.MigrationRepo, error) {
	if m.MigrationRepoErr != nil {
		return nil, m.MigrationRepoErr
	}
	for _, mr := range m.MigrationRepos {
		if mr != nil && mr.ID == repoID {
			return mr, nil
		}
	}
	return nil, corebridge.ErrNotFound
}

func (m *Mock) ListMigrationRuns(_ context.Context, campaignID, repoID uint, offset, limit int) ([]*coremodel.MigrationRun, int64, error) {
	out := []*coremodel.MigrationRun{}
	for _, r := range m.MigrationRuns {
		if r == nil {
			continue
		}
		if campaignID != 0 && r.CampaignID != campaignID {
			continue
		}
		if repoID != 0 && r.RepoID != repoID {
			continue
		}
		out = append(out, r)
	}
	total := m.MigrationRunsTotal
	if total == 0 {
		total = int64(len(out))
	}
	if offset > len(out) {
		offset = len(out)
	}
	end := len(out)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return out[offset:end], total, nil
}

func (m *Mock) PrepareMigration(_ context.Context, campaignID uint) (*coremigration.PrepareReport, error) {
	m.MigrationPrepareCalled = true
	m.MigrationPrepareCampaign = campaignID
	if m.MigrationPrepareErr != nil {
		return nil, m.MigrationPrepareErr
	}
	if m.MigrationPrepareReport != nil {
		return m.MigrationPrepareReport, nil
	}
	return &coremigration.PrepareReport{CampaignID: campaignID, Passed: true}, nil
}

func (m *Mock) VerifyMigration(_ context.Context, campaignID uint) (*coremigration.ParityReport, error) {
	m.MigrationVerifyCalled = true
	m.MigrationVerifyCampaign = campaignID
	if m.MigrationVerifyErr != nil {
		return nil, m.MigrationVerifyErr
	}
	if m.MigrationVerifyReport != nil {
		return m.MigrationVerifyReport, nil
	}
	return &coremigration.ParityReport{Passed: true}, nil
}

func (m *Mock) CutoverMigration(_ context.Context, campaignID uint) (*coremigration.CutoverReport, error) {
	m.MigrationCutoverCalled = true
	m.MigrationCutoverCampaign = campaignID
	if m.MigrationCutoverErr != nil {
		return nil, m.MigrationCutoverErr
	}
	if m.MigrationCutoverReport != nil {
		return m.MigrationCutoverReport, nil
	}
	return &coremigration.CutoverReport{CampaignID: campaignID, Completed: true}, nil
}

func (m *Mock) RollbackMigration(_ context.Context, campaignID uint, reason string) error {
	m.MigrationRollbackCalled = true
	m.MigrationRollbackCampaign = campaignID
	m.MigrationRollbackReason = reason
	return m.MigrationRollbackErr
}

func (m *Mock) GetMigrationParity(_ context.Context, repoID uint) (*coremigration.ParityReport, error) {
	m.MigrationParityRepoID = repoID
	if m.MigrationParityErr != nil {
		return nil, m.MigrationParityErr
	}
	if m.MigrationParity != nil {
		return m.MigrationParity, nil
	}
	for _, mr := range m.MigrationRepos {
		if mr != nil && mr.ID == repoID {
			return &coremigration.ParityReport{Passed: true}, nil
		}
	}
	return nil, corebridge.ErrNotFound
}

func (m *Mock) ListMigrationWaivers(_ context.Context, repoID uint) ([]*corebridge.MigrationWaiver, error) {
	if m.MigrationWaiverErr != nil {
		return nil, m.MigrationWaiverErr
	}
	out := []*corebridge.MigrationWaiver{}
	for _, w := range m.MigrationWaivers {
		if w != nil && w.RepoID == repoID {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *Mock) AddMigrationWaiver(_ context.Context, repoID uint, category, key, reason, waivedBy string) (*corebridge.MigrationWaiver, error) {
	m.MigrationWaiverCalled = true
	m.MigrationWaiverRepoID = repoID
	m.MigrationWaiverCategory = category
	m.MigrationWaiverKey = key
	m.MigrationWaiverReason = reason
	m.MigrationWaiverWaivedBy = waivedBy
	if m.MigrationWaiverErr != nil {
		return nil, m.MigrationWaiverErr
	}
	w := &corebridge.MigrationWaiver{
		ID: uint(len(m.MigrationWaivers) + 1), RepoID: repoID,
		Category: category, Key: key, Reason: reason, WaivedBy: waivedBy,
	}
	for _, mr := range m.MigrationRepos {
		if mr != nil && mr.ID == repoID {
			w.CampaignID = mr.CampaignID
			break
		}
	}
	m.MigrationWaivers = append(m.MigrationWaivers, w)
	return w, nil
}
