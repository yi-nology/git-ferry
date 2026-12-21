package commands

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/stringx"
	"github.com/spf13/cobra"

	"github.com/yi-nology/git-ferry/internal/cli/client"
	"github.com/yi-nology/git-ferry/internal/cli/config"
	"github.com/yi-nology/git-ferry/internal/cli/output"
)

// ---------- migration(仓库搬迁双写) ----------
//
// 首期面向 GitLab 跨实例搬迁(旧实例 → 新实例):旧仓唯一可写,新仓只读跟随。
// 活动阶段:prepare → dual_write → verifying → cutover → completed /
//           rolled_back / failed。
//
// 标准流程:create → add-repo → prepare → (双写/回扫收敛) → verify → cutover
//           (失败或人工中止时 rollback)。

// newMigrationCmd 搬迁命令组。
func newMigrationCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migration",
		Short: "仓库搬迁双写(GitLab 跨实例迁移)",
		Long: "仓库搬迁双写:把旧 GitLab 实例的仓库(Git 引用 + 平台元数据)搬迁到新实例。\n" +
			"旧仓是唯一写入入口,新仓在双写期只读跟随;切换前做一致性门禁,失败可回滚。\n" +
			"阶段:prepare → dual_write → verifying → cutover → completed / rolled_back / failed。\n" +
			"标准流程:create → add-repo → prepare → 观察双写/回扫 → verify → cutover。\n" +
			"写操作(create/add-repo/prepare/verify/waiver-*/rollback)与危险操作(cutover)\n" +
			"需要 --yes 跳过确认(脚本/Agent 场景);+list/+get/+repos/+runs/+parity/+waivers 为只读。",
	}
	cmd.AddCommand(
		mig("+list", "列出搬迁活动", migrationList, migFlagProjectID),
		mig("+get", "查看搬迁活动详情", migrationGet, migFlagID),
		mig("+create", "创建搬迁活动(写)", migrationCreate, migFlagCreate),
		mig("+add-repo", "向活动添加仓库对(写)", migrationAddRepo, migFlagAddRepo),
		mig("+repos", "列出活动下的仓库对", migrationRepos, migFlagCampaignID),
		mig("+prepare", "执行预检+建目标仓+Git/元数据种子(写,长操作)", migrationPrepare, migFlagCampaignID),
		mig("+verify", "执行一致性校验并进入 verifying(写)", migrationVerify, migFlagCampaignID),
		mig("+cutover", "冻结源仓、最终追平并启用目标仓(危险)", migrationCutover, migFlagCampaignID),
		mig("+rollback", "中止活动:解冻源仓并清理接线(危险)", migrationRollback, migFlagRollback),
		mig("+runs", "列出搬迁运行记录", migrationRuns, migFlagRuns),
		mig("+parity", "查看仓库对最近一次一致性报告", migrationParity, migFlagRepoID),
		mig("+waivers", "列出仓库对的豁免项", migrationWaivers, migFlagRepoID),
		mig("+waiver-add", "登记一致性豁免(写)", migrationWaiverAdd, migFlagWaiverAdd),
		mig("+waiver-delete", "撤销一致性豁免(写)", migrationWaiverDelete, migFlagWaiverDelete),
	)
	return cmd
}

// mig 声明一个搬迁子命令,并挂上全部搬迁 flags。
// 各命令真正会读的 flag 集由 allowlist 限定;显式设置了未允许的 flag 直接报错
// (与 histsync 同一道闸门,避免静默丢弃参数)。
func mig(name, short string, fn runFunc, allowed []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   name,
		Short: short,
		Run:   runWith(fn),
		PreRunE: func(c *cobra.Command, args []string) error {
			return rejectUnusedFlags(c, allowed)
		},
	}
	f := cmd.Flags()
	f.String("project-id", "", "项目 ID(可选;默认按当前/默认项目)")
	f.String("id", "", "搬迁活动 ID")
	f.String("campaign-id", "", "搬迁活动 ID")
	f.String("repo-id", "", "搬迁仓库对 ID")
	f.String("source-platform-id", "", "源 GitLab 平台 ID")
	f.String("target-platform-id", "", "目标 GitLab 平台 ID")
	f.String("source-repo-key", "", "源仓库 key(取自仓库表)")
	f.String("target-owner", "", "目标命名空间/owner")
	f.String("target-name", "", "目标仓库名")
	f.String("name", "", "搬迁活动名称")
	f.String("description", "", "搬迁活动描述")
	f.String("callback-url", "", "源仓 webhook 回调地址(prepare 必需,需源 GitLab 可达)")
	f.String("metadata-types", "", "元数据类型,逗号分隔(可空=仅 Git 双写):label,milestone,issue,issue_comment,pull_request,cr_comment,release,wiki_page,protected_branch,member,setting")
	f.String("seed-strategy", "api_replay", "种子策略(默认 api_replay)")
	f.String("reason", "", "原因(rollback/豁免,审计用)")
	f.String("category", "", "豁免类别(取 +parity 的 blocking 项 category,如 release/member/issue/label 等;mapping/iid/refs 不可豁免)")
	f.String("key", "", "豁免对象 key(与 category 一起定位)")
	return cmd
}

var (
	migFlagProjectID = []string{"project-id"}
	migFlagID        = []string{"id"}
	migFlagCreate    = []string{
		"project-id", "name", "description", "source-platform-id", "target-platform-id",
		"callback-url", "metadata-types", "seed-strategy",
	}
	migFlagAddRepo      = []string{"campaign-id", "source-repo-key", "target-owner", "target-name"}
	migFlagCampaignID   = []string{"campaign-id"}
	migFlagRollback     = []string{"campaign-id", "reason"}
	migFlagRuns         = []string{"campaign-id", "repo-id"}
	migFlagRepoID       = []string{"repo-id"}
	migFlagWaiverAdd    = []string{"repo-id", "category", "key", "reason"}
	migFlagWaiverDelete = []string{"repo-id", "category", "key"}
)

// migRequire 必填字符串 flag(去空白后不能为空)。
func migRequire(cmd *cobra.Command, name string) (string, error) {
	v := strings.TrimSpace(flagStr(cmd, name))
	if v == "" {
		return "", errors.New(fmt.Sprintf("缺少必填参数 --%s", name))
	}
	return v, nil
}

// migUintFlag 读取正整数 ID flag;required=true 且缺失时本地报错。
// 返回 (值, 是否提供, 错误):可选 flag 未提供时为 (0,false,nil)。
func migUintFlag(cmd *cobra.Command, name string, required bool) (uint64, bool, error) {
	raw := strings.TrimSpace(flagStr(cmd, name))
	if raw == "" {
		if required {
			return 0, false, errors.New(fmt.Sprintf("缺少必填参数 --%s", name))
		}
		return 0, false, nil
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		return 0, false, errors.New(fmt.Sprintf("--%s 必须是正整数，实际 %q", name, raw))
	}
	return n, true, nil
}

// ---------- 活动 ----------

func migrationList(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	q := url.Values{}
	if projectID, ok, err := migUintFlag(cmd, "project-id", false); err != nil {
		return nil, err
	} else if ok {
		q.Set("project_id", strconv.FormatUint(projectID, 10))
	}
	return c.Get("/api/v1/migrations", q)
}

func migrationGet(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	id, _, err := migUintFlag(cmd, "id", true)
	if err != nil {
		return nil, err
	}
	return c.Get("/api/v1/migration", url.Values{"id": {strconv.FormatUint(id, 10)}})
}

func migrationCreate(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	name, err := migRequire(cmd, "name")
	if err != nil {
		return nil, err
	}
	srcPlatformID, _, err := migUintFlag(cmd, "source-platform-id", true)
	if err != nil {
		return nil, err
	}
	tgtPlatformID, _, err := migUintFlag(cmd, "target-platform-id", true)
	if err != nil {
		return nil, err
	}
	if srcPlatformID == tgtPlatformID {
		return nil, errors.New("--source-platform-id 与 --target-platform-id 不能相同(首期仅支持跨实例搬迁)")
	}
	callbackURL, err := migRequire(cmd, "callback-url")
	if err != nil {
		return nil, err
	}
	metadataTypes := stringx.SplitCSVNonEmpty(flagStr(cmd, "metadata-types"))
	if metadataTypes == nil {
		metadataTypes = []string{}
	}
	seedStrategy := strings.TrimSpace(flagOr(cmd, "seed-strategy", "api_replay"))
	projectID, hasProjectID, err := migUintFlag(cmd, "project-id", false)
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("创建搬迁活动 " + name); denied != nil {
		return denied, nil
	}
	body := map[string]any{
		"name":               name,
		"description":        strings.TrimSpace(flagStr(cmd, "description")),
		"source_platform_id": srcPlatformID,
		"target_platform_id": tgtPlatformID,
		"callback_url":       callbackURL,
		"metadata_types":     metadataTypes,
		"seed_strategy":      seedStrategy,
	}
	if hasProjectID {
		body["project_id"] = projectID
	}
	return c.Post("/api/v1/migration/create", body)
}

// ---------- 仓库对 ----------

func migrationAddRepo(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	sourceRepoKey, err := migRequire(cmd, "source-repo-key")
	if err != nil {
		return nil, err
	}
	targetOwner, err := migRequire(cmd, "target-owner")
	if err != nil {
		return nil, err
	}
	targetName, err := migRequire(cmd, "target-name")
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("向搬迁活动 " + strconv.FormatUint(campaignID, 10) + " 添加仓库对 " + sourceRepoKey); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/repo/add", map[string]any{
		"campaign_id":     campaignID,
		"source_repo_key": sourceRepoKey,
		"target_owner":    targetOwner,
		"target_name":     targetName,
	})
}

func migrationRepos(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	return c.Get("/api/v1/migration/repos", url.Values{
		"campaign_id": {strconv.FormatUint(campaignID, 10)},
	})
}

// ---------- 阶段动作 ----------

func migrationPrepare(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("对搬迁活动 " + strconv.FormatUint(campaignID, 10) + " 执行 prepare(建目标仓、注册 webhook、全量种子)"); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/prepare", map[string]any{"campaign_id": campaignID})
}

func migrationVerify(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("对搬迁活动 " + strconv.FormatUint(campaignID, 10) + " 执行 verify(重算一致性并更新活动/仓库阶段与报告)"); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/verify", map[string]any{"campaign_id": campaignID})
}

func migrationCutover(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("对搬迁活动 " + strconv.FormatUint(campaignID, 10) + " 执行 cutover(归档冻结源仓、启用目标仓)"); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/cutover", map[string]any{"campaign_id": campaignID})
}

func migrationRollback(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	reason, err := migRequire(cmd, "reason")
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("回滚搬迁活动 " + strconv.FormatUint(campaignID, 10) + "(原因: " + reason + ")"); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/rollback", map[string]any{
		"campaign_id": campaignID,
		"reason":      reason,
	})
}

// ---------- 记录 / 一致性 / 豁免 ----------

func migrationRuns(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	campaignID, _, err := migUintFlag(cmd, "campaign-id", true)
	if err != nil {
		return nil, err
	}
	q := url.Values{"campaign_id": {strconv.FormatUint(campaignID, 10)}}
	if repoID, ok, rerr := migUintFlag(cmd, "repo-id", false); rerr != nil {
		return nil, rerr
	} else if ok {
		q.Set("repo_id", strconv.FormatUint(repoID, 10))
	}
	return c.Get("/api/v1/migration/runs", q)
}

func migrationParity(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	repoID, _, err := migUintFlag(cmd, "repo-id", true)
	if err != nil {
		return nil, err
	}
	return c.Get("/api/v1/migration/parity", url.Values{
		"repo_id": {strconv.FormatUint(repoID, 10)},
	})
}

func migrationWaivers(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	repoID, _, err := migUintFlag(cmd, "repo-id", true)
	if err != nil {
		return nil, err
	}
	return c.Get("/api/v1/migration/waivers", url.Values{
		"repo_id": {strconv.FormatUint(repoID, 10)},
	})
}

func migrationWaiverAdd(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	repoID, _, err := migUintFlag(cmd, "repo-id", true)
	if err != nil {
		return nil, err
	}
	category, err := migRequire(cmd, "category")
	if err != nil {
		return nil, err
	}
	key, err := migRequire(cmd, "key")
	if err != nil {
		return nil, err
	}
	reason, err := migRequire(cmd, "reason")
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("为仓库对 " + strconv.FormatUint(repoID, 10) + " 登记豁免 " + category + ":" + key); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/waiver", map[string]any{
		"repo_id":  repoID,
		"category": category,
		"key":      key,
		"reason":   reason,
	})
}

func migrationWaiverDelete(c *client.Client, _ *config.Config, cmd *cobra.Command, _ []string) (*output.Envelope, error) {
	repoID, _, err := migUintFlag(cmd, "repo-id", true)
	if err != nil {
		return nil, err
	}
	category, err := migRequire(cmd, "category")
	if err != nil {
		return nil, err
	}
	key, err := migRequire(cmd, "key")
	if err != nil {
		return nil, err
	}
	if denied := confirmDanger("撤销仓库对 " + strconv.FormatUint(repoID, 10) + " 的豁免 " + category + ":" + key); denied != nil {
		return denied, nil
	}
	return c.Post("/api/v1/migration/waiver/delete", map[string]any{
		"repo_id":  repoID,
		"category": category,
		"key":      key,
	})
}
