package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	coremigration "github.com/yi-nology/git-ferry-core/migration"
	coremodel "github.com/yi-nology/git-ferry-core/model"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/authz"
)

// 仓库搬迁双写(migration)工具。
//
// 与 histsync 工具面口径一致:
//   - 只读查询(migration_list/get/parity/waiver_list)直接执行;
//   - 写/危险动作(migration_create/add_repo/prepare/verify/cutover/rollback/waiver_add)
//     按危险工具处理(注册处 addDanger),走 dangerGuardProject:
//     角色闸门 + 项目写作用域 + 用户确认 + 权限策略。
//
// 项目归属解析:活动用 campaign.ProjectID;仓库对先取 repo 再取所属活动。
// migration_prepare 等阶段动作在 core 内是同步执行的,可能耗时较长:
// 这里直接把调用方 ctx 传给 core,上下文取消/超时会向下传导。

// failedJSON 构造写工具失败负载(status=failed + error)。
func failedJSON(msg string) string {
	return marshalJSON(map[string]any{"status": "failed", "error": msg})
}

// marshalObjectWith 把结构体/报告序列化为 JSON 对象并附加额外顶层字段
// (例如 status=ok / repo_id),保留报告原有顶层字段,便于模型与调用方直接读取。
func marshalObjectWith(v any, extra map[string]any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return errJSON("结果序列化失败", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return errJSON("结果序列化失败", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	for k, val := range extra {
		out[k] = val
	}
	return marshalJSON(out)
}

// ===== 只读:活动列表 =====

type migrationListInput struct {
	ProjectID uint `json:"project_id,omitempty" jsonschema:"按项目 ID 过滤,可选(0=全部)"`
	Offset    int  `json:"offset,omitempty" jsonschema:"分页偏移量,默认 0"`
	Limit     int  `json:"limit,omitempty" jsonschema:"每页条数,默认 20,最大 100"`
}

func (r *Registry) listMigrationCampaigns(ctx context.Context, in migrationListInput) (string, error) {
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	list, total, err := r.svc.ListMigrationCampaigns(ctx, in.ProjectID, offset, limit)
	if err != nil {
		return errJSON("查询搬迁活动列表失败", err), nil
	}
	campaigns := list
	if campaigns == nil {
		campaigns = []*corebridge.MigrationCampaign{}
	}
	out := map[string]any{
		"total":     total,
		"offset":    offset,
		"limit":     limit,
		"returned":  len(campaigns),
		"campaigns": campaigns,
	}
	if int64(offset+len(campaigns)) < total {
		out["truncated"] = true
		out["notice"] = "本页只返回部分搬迁活动,还有更多,请用 offset 继续翻页"
	}
	return marshalJSON(out), nil
}

// ===== 只读:活动详情 =====

type migrationGetInput struct {
	CampaignID uint `json:"campaign_id" jsonschema:"搬迁活动 ID"`
}

// migrationParitySummary 仓库对最近一次 Parity 报告的摘要。
type migrationParitySummary struct {
	RepoID           uint   `json:"repo_id"`
	SourceRepoKey    string `json:"source_repo_key,omitempty"`
	Passed           bool   `json:"passed"`
	Stale            bool   `json:"stale,omitempty"`
	BlockingCount    int    `json:"blocking_count"`
	WarningCount     int    `json:"warning_count"`
	UnsupportedCount int    `json:"unsupported_count"`
	GeneratedAt      string `json:"generated_at,omitempty"`
	Error            string `json:"error,omitempty"`
}

func migrationParitySummaries(repos []*corebridge.MigrationRepo) []migrationParitySummary {
	out := []migrationParitySummary{}
	for _, mr := range repos {
		if mr == nil || strings.TrimSpace(mr.Parity) == "" {
			continue
		}
		sum := migrationParitySummary{RepoID: mr.ID, SourceRepoKey: mr.SourceRepoKey}
		var rep coremigration.ParityReport
		if err := json.Unmarshal([]byte(mr.Parity), &rep); err != nil {
			sum.Error = "parity 报告解析失败: " + err.Error()
			out = append(out, sum)
			continue
		}
		sum.Passed = rep.Passed
		sum.Stale = rep.Stale
		sum.BlockingCount = len(rep.Blocking)
		sum.WarningCount = len(rep.Warnings)
		sum.UnsupportedCount = len(rep.Unsupported)
		if !rep.GeneratedAt.IsZero() {
			sum.GeneratedAt = rep.GeneratedAt.Format(time.RFC3339)
		}
		out = append(out, sum)
	}
	return out
}

func (r *Registry) getMigrationCampaign(ctx context.Context, in migrationGetInput) (string, error) {
	if in.CampaignID == 0 {
		return errJSON("campaign_id 必填", nil), nil
	}
	camp, err := r.svc.GetMigrationCampaign(ctx, in.CampaignID)
	if err != nil {
		if corebridge.Classify(err) == corebridge.ErrorClassNotFound {
			return msgJSON(map[string]any{
				"found":   false,
				"message": fmt.Sprintf("未找到搬迁活动 %d", in.CampaignID),
			}), nil
		}
		return errJSON("查询搬迁活动失败", err), nil
	}
	repos, err := r.svc.ListMigrationRepos(ctx, in.CampaignID)
	if err != nil {
		return errJSON("查询搬迁仓库对失败", err), nil
	}
	if repos == nil {
		repos = []*corebridge.MigrationRepo{}
	}
	runs, runsTotal, runsErr := r.svc.ListMigrationRuns(ctx, in.CampaignID, 0, 0, 5)
	if runs == nil {
		runs = []*coremodel.MigrationRun{}
	}
	out := map[string]any{
		"campaign":          camp,
		"repos":             repos,
		"recent_runs":       runs,
		"recent_runs_total": runsTotal,
		"parity_summaries":  migrationParitySummaries(repos),
	}
	if strings.TrimSpace(camp.Policy) != "" {
		var policy map[string]any
		if perr := json.Unmarshal([]byte(camp.Policy), &policy); perr == nil {
			out["policy"] = policy
		}
	}
	if runsErr != nil {
		// 查询失败必须显式暴露,不得静默当成"没有运行记录"。
		out["recent_runs_error"] = runsErr.Error()
	}
	return marshalJSON(out), nil
}

// ===== 写:创建活动 =====

type migrationCreateInput struct {
	Name             string   `json:"name" jsonschema:"搬迁活动名称"`
	Description      string   `json:"description,omitempty" jsonschema:"活动描述,可选"`
	SourcePlatformID uint     `json:"source_platform_id" jsonschema:"源 GitLab 平台 ID"`
	TargetPlatformID uint     `json:"target_platform_id" jsonschema:"目标 GitLab 平台 ID(须与源平台为不同实例)"`
	CallbackURL      string   `json:"callback_url" jsonschema:"源仓 webhook 回调地址(必填;多仓库活动用 {repo_key} 占位符,prepare 替换为各源仓 key)"`
	MetadataTypes    []string `json:"metadata_types,omitempty" jsonschema:"要搬迁的元数据类型列表;空=仅 Git 双写。支持 label/milestone/issue/issue_comment/pull_request/cr_comment/release/wiki_page/protected_branch/member/setting"`
	SeedStrategy     string   `json:"seed_strategy,omitempty" jsonschema:"Git 种子策略,可选,当前仅支持 api_replay(默认)"`
	ProjectID        uint     `json:"project_id,omitempty" jsonschema:"所属项目 ID,可选(默认项目)"`
}

func (r *Registry) createMigrationCampaign(ctx context.Context, in migrationCreateInput) (string, error) { //nolint:gocritic // MCP tool handler uses value input for schema reflection
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return failedJSON("name 必填"), nil
	}
	if in.SourcePlatformID == 0 || in.TargetPlatformID == 0 {
		return failedJSON("source_platform_id 与 target_platform_id 必填"), nil
	}
	if in.SourcePlatformID == in.TargetPlatformID {
		return failedJSON("source_platform_id 与 target_platform_id 不能相同(仅支持跨实例搬迁)"), nil
	}
	seedStrategy := strings.TrimSpace(in.SeedStrategy)
	if seedStrategy != "" && seedStrategy != "api_replay" {
		return failedJSON(fmt.Sprintf("seed_strategy %q 不支持(当前仅支持 api_replay)", seedStrategy)), nil
	}
	if err := coremodel.ValidateMigrationMetadataTypes(in.MetadataTypes); err != nil {
		return failedJSON(err.Error()), nil
	}
	if strings.TrimSpace(in.CallbackURL) == "" {
		return failedJSON("callback_url 必填(源仓 webhook 回调地址)"), nil
	}
	projectID := normalizeProjectID(in.ProjectID)
	return r.dangerGuardProject(ctx, "migration_create", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationCreateInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		camp, err := r.svc.CreateMigrationCampaign(ctx, &coremodel.CreateMigrationCampaignRequest{
			ProjectID:        normalizeProjectID(in.ProjectID),
			Name:             strings.TrimSpace(in.Name),
			Description:      strings.TrimSpace(in.Description),
			SourcePlatformID: in.SourcePlatformID,
			TargetPlatformID: in.TargetPlatformID,
			MetadataTypes:    in.MetadataTypes,
			SeedStrategy:     strings.TrimSpace(in.SeedStrategy),
			CallbackURL:      strings.TrimSpace(in.CallbackURL),
		})
		if err != nil {
			return failedJSON("创建搬迁活动失败: " + err.Error()), nil
		}
		return marshalJSON(map[string]any{"status": "ok", "campaign": camp}), nil
	})
}

// ===== 写:添加仓库对 =====

type migrationAddRepoInput struct {
	CampaignID    uint   `json:"campaign_id" jsonschema:"搬迁活动 ID"`
	SourceRepoKey string `json:"source_repo_key" jsonschema:"源仓库 key(须属于活动源平台与项目)"`
	TargetOwner   string `json:"target_owner" jsonschema:"目标平台 owner/group"`
	TargetName    string `json:"target_name" jsonschema:"目标仓库名"`
}

func (r *Registry) addMigrationRepo(ctx context.Context, in migrationAddRepoInput) (string, error) {
	if in.CampaignID == 0 {
		return failedJSON("campaign_id 必填"), nil
	}
	sourceRepoKey := strings.TrimSpace(in.SourceRepoKey)
	targetOwner := strings.TrimSpace(in.TargetOwner)
	targetName := strings.TrimSpace(in.TargetName)
	if sourceRepoKey == "" || targetOwner == "" || targetName == "" {
		return failedJSON("source_repo_key、target_owner、target_name 必填"), nil
	}
	projectID, err := r.migrationCampaignProjectID(ctx, in.CampaignID)
	if err != nil {
		return errJSON("解析搬迁活动项目归属失败", err), nil
	}
	// 跨项目引用守卫(与 HTTP requireRepoWrite 同口径):持有活动项目写权限,
	// 不得把别的项目的源仓库拉进搬迁;源仓库读取失败必须 fail-closed,不得放行确认。
	src, serr := r.svc.GetRepo(ctx, sourceRepoKey)
	if serr != nil || src == nil {
		if serr != nil {
			return failedJSON("源仓库不存在或读取失败: " + serr.Error()), nil
		}
		return failedJSON("源仓库不存在: " + sourceRepoKey), nil
	}
	if werr := r.requireProjectWrite(ctx, "migration_add_repo", src.ProjectID); werr != nil {
		return failedJSON(werr.Error()), nil
	}
	return r.dangerGuardProject(ctx, "migration_add_repo", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationAddRepoInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		mr, err := r.svc.AddMigrationRepo(ctx, in.CampaignID, &coremodel.AddMigrationRepoRequest{
			SourceRepoKey: strings.TrimSpace(in.SourceRepoKey),
			TargetOwner:   strings.TrimSpace(in.TargetOwner),
			TargetName:    strings.TrimSpace(in.TargetName),
		})
		if err != nil {
			return failedJSON("添加搬迁仓库对失败: " + err.Error()), nil
		}
		return marshalJSON(map[string]any{
			"status":          "ok",
			"id":              mr.ID,
			"campaign_id":     mr.CampaignID,
			"state":           mr.State,
			"target_repo_key": mr.TargetRepoKey,
			"repo":            mr,
		}), nil
	})
}

// ===== 写:阶段动作 prepare / verify / cutover / rollback =====

type migrationCampaignRef struct {
	CampaignID uint `json:"campaign_id" jsonschema:"搬迁活动 ID"`
}

// reportStatus 把报告布尔结果映射为工具状态:未通过/未完成不得伪装 status=ok。
func reportStatus(ok bool) string {
	if ok {
		return "ok"
	}
	return "failed"
}

func (r *Registry) prepareMigration(ctx context.Context, in migrationCampaignRef) (string, error) {
	if in.CampaignID == 0 {
		return failedJSON("campaign_id 必填"), nil
	}
	projectID, err := r.migrationCampaignProjectID(ctx, in.CampaignID)
	if err != nil {
		return errJSON("解析搬迁活动项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "migration_prepare", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationCampaignRef
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		// 同步长操作:ctx 向下传导,调用方取消/超时会中止执行;core 侧对补偿步骤使用脱钩 ctx。
		rep, err := r.svc.PrepareMigration(ctx, in.CampaignID)
		if err != nil {
			return failedJSON("执行搬迁 prepare 失败: " + err.Error()), nil
		}
		return marshalObjectWith(rep, map[string]any{"status": reportStatus(rep.Passed)}), nil
	})
}

func (r *Registry) verifyMigration(ctx context.Context, in migrationCampaignRef) (string, error) {
	if in.CampaignID == 0 {
		return failedJSON("campaign_id 必填"), nil
	}
	projectID, err := r.migrationCampaignProjectID(ctx, in.CampaignID)
	if err != nil {
		return errJSON("解析搬迁活动项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "migration_verify", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationCampaignRef
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		rep, err := r.svc.VerifyMigration(ctx, in.CampaignID)
		if err != nil {
			return failedJSON("执行搬迁一致性校验失败: " + err.Error()), nil
		}
		return marshalObjectWith(rep, map[string]any{"status": reportStatus(rep.Passed)}), nil
	})
}

// cutoverMigration 危险操作:冻结源仓、最终追平、启用目标仓。
// 必须先经 dangerGuardProject 的用户确认链路(未确认时返回 confirmation_required,不执行)。
func (r *Registry) cutoverMigration(ctx context.Context, in migrationCampaignRef) (string, error) {
	if in.CampaignID == 0 {
		return failedJSON("campaign_id 必填"), nil
	}
	projectID, err := r.migrationCampaignProjectID(ctx, in.CampaignID)
	if err != nil {
		return errJSON("解析搬迁活动项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "migration_cutover", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationCampaignRef
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		rep, err := r.svc.CutoverMigration(ctx, in.CampaignID)
		if err != nil {
			return failedJSON("执行搬迁 cutover 失败: " + err.Error()), nil
		}
		return marshalObjectWith(rep, map[string]any{"status": reportStatus(rep.Completed)}), nil
	})
}

type migrationRollbackInput struct {
	CampaignID uint   `json:"campaign_id" jsonschema:"搬迁活动 ID"`
	Reason     string `json:"reason" jsonschema:"回滚原因(审计留痕,必填)"`
}

func (r *Registry) rollbackMigration(ctx context.Context, in migrationRollbackInput) (string, error) {
	if in.CampaignID == 0 {
		return failedJSON("campaign_id 必填"), nil
	}
	if strings.TrimSpace(in.Reason) == "" {
		return failedJSON("reason 必填"), nil
	}
	projectID, err := r.migrationCampaignProjectID(ctx, in.CampaignID)
	if err != nil {
		return errJSON("解析搬迁活动项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "migration_rollback", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationRollbackInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		if err := r.svc.RollbackMigration(ctx, in.CampaignID, strings.TrimSpace(in.Reason)); err != nil {
			return failedJSON("回滚搬迁活动失败: " + err.Error()), nil
		}
		return marshalJSON(map[string]any{
			"status":      "ok",
			"success":     true,
			"campaign_id": in.CampaignID,
			"message":     "搬迁活动已回滚",
		}), nil
	})
}

// ===== 只读:仓库对 Parity =====

type migrationParityInput struct {
	RepoID uint `json:"repo_id" jsonschema:"搬迁仓库对 ID"`
}

func (r *Registry) getMigrationParity(ctx context.Context, in migrationParityInput) (string, error) {
	if in.RepoID == 0 {
		return errJSON("repo_id 必填", nil), nil
	}
	rep, err := r.svc.GetMigrationParity(ctx, in.RepoID)
	if err != nil {
		if corebridge.Classify(err) == corebridge.ErrorClassNotFound {
			return msgJSON(map[string]any{
				"found":   false,
				"message": fmt.Sprintf("未找到搬迁仓库对 %d", in.RepoID),
			}), nil
		}
		return errJSON("查询搬迁一致性报告失败", err), nil
	}
	return marshalObjectWith(rep, map[string]any{"repo_id": in.RepoID}), nil
}

// ===== 写:登记豁免 =====

type migrationWaiverAddInput struct {
	RepoID   uint   `json:"repo_id" jsonschema:"搬迁仓库对 ID"`
	Category string `json:"category" jsonschema:"检查类别(来自 parity blocking 项;mapping/iid/refs 禁止豁免)"`
	Key      string `json:"key" jsonschema:"检查项 key(来自 parity blocking 项,常带 <source_repo_key>: 前缀)"`
	Reason   string `json:"reason" jsonschema:"豁免原因(审计留痕,必填)"`
}

// migrationWaivedBy 豁免登记人:优先取已认证主体用户名,缺省记 "agent"。
func migrationWaivedBy(ctx context.Context) string {
	if p, ok := authz.PrincipalFromContext(ctx); ok {
		if u := strings.TrimSpace(p.Username); u != "" {
			return u
		}
		if a := strings.TrimSpace(p.Actor()); a != "" {
			return a
		}
	}
	return "agent"
}

func (r *Registry) addMigrationWaiver(ctx context.Context, in migrationWaiverAddInput) (string, error) {
	if in.RepoID == 0 {
		return failedJSON("repo_id 必填"), nil
	}
	if strings.TrimSpace(in.Category) == "" || strings.TrimSpace(in.Key) == "" || strings.TrimSpace(in.Reason) == "" {
		return failedJSON("category、key、reason 必填"), nil
	}
	switch strings.ToLower(strings.TrimSpace(in.Category)) {
	case "mapping", "iid", "refs":
		return failedJSON("category " + strings.TrimSpace(in.Category) + " 不允许豁免(mapping/iid/refs 属数据一致性底线)"), nil
	}
	projectID, err := r.migrationRepoProjectID(ctx, in.RepoID)
	if err != nil {
		return errJSON("解析搬迁仓库对项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "migration_waiver_add", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in migrationWaiverAddInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return failedJSON("参数解析失败: " + err.Error()), nil
		}
		w, err := r.svc.AddMigrationWaiver(ctx, in.RepoID,
			strings.TrimSpace(in.Category), strings.TrimSpace(in.Key),
			strings.TrimSpace(in.Reason), migrationWaivedBy(ctx))
		if err != nil {
			return failedJSON("登记搬迁豁免失败: " + err.Error()), nil
		}
		return marshalJSON(map[string]any{"status": "ok", "waiver": w}), nil
	})
}

// ===== 只读:豁免列表 =====

type migrationWaiverListInput struct {
	RepoID uint `json:"repo_id" jsonschema:"搬迁仓库对 ID"`
}

func (r *Registry) listMigrationWaivers(ctx context.Context, in migrationWaiverListInput) (string, error) {
	if in.RepoID == 0 {
		return errJSON("repo_id 必填", nil), nil
	}
	list, err := r.svc.ListMigrationWaivers(ctx, in.RepoID)
	if err != nil {
		if corebridge.Classify(err) == corebridge.ErrorClassNotFound {
			return msgJSON(map[string]any{
				"found":   false,
				"message": fmt.Sprintf("未找到搬迁仓库对 %d", in.RepoID),
			}), nil
		}
		return errJSON("列出搬迁豁免失败", err), nil
	}
	waivers := list
	if waivers == nil {
		waivers = []*corebridge.MigrationWaiver{}
	}
	return marshalJSON(map[string]any{
		"repo_id": in.RepoID,
		"total":   len(waivers),
		"waivers": waivers,
	}), nil
}
