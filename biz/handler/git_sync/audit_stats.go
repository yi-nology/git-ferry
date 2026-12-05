package git_sync

import (
	"context"
	"regexp"
	"sort"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"

	"github.com/yi-nology/git-ferry/internal/corebridge"
	"github.com/yi-nology/git-ferry/internal/pkg/response"
)

// ===== E3 审计统计（拒绝/失败/安全事件） =====

var auditProjectIDPattern = regexp.MustCompile(`project_id=(\d+)`)

type auditCountItem struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type auditSummary struct {
	Total           int64 `json:"total"`
	Denied          int   `json:"denied"`
	Failed          int   `json:"failed"`
	LoginFailures   int   `json:"login_failures"`
	CSRFDenied      int   `json:"csrf_denied"`
	SecurityEvents  int   `json:"security_events"`
	DistinctActors  int   `json:"distinct_actors"`
	DistinctDeniers int   `json:"distinct_deniers"`
}

type auditDailyCount struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// AuditStats GET /api/v1/ops/audit-stats
//
// 对选定时间窗（默认 30 天）的审计日志做只读聚合：总数 / 拒绝 / 失败 /
// 登录失败 / CSRF 拒绝，以及按 action、资源、actor、拒绝项目、日期的分布。
// 全局 admin；`actor` 可把统计收窄到单个人。
//
// 日志按页扫描，最多 limit 条（默认 5000，最大 10000）；实际库内更多时
// 返回 truncated=true —— 统计只代表扫描到的这一窗口，不冒充全量。
func AuditStats(ctx context.Context, c *app.RequestContext) {
	if !RequireGlobalAdmin(c) {
		return
	}
	svc := GetSyncService()
	if svc == nil {
		response.InternalError(c, "service unavailable")
		return
	}

	days := convert.Str2Int(c.Query("days"), 30)
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		days = 365
	}
	limit := convert.Str2Int(c.Query("limit"), 5000)
	if limit < 100 {
		limit = 100
	}
	if limit > 10000 {
		limit = 10000
	}
	actor := c.Query("actor")
	since := time.Now().AddDate(0, 0, -days).Format("2006-01-02")
	filter := &corebridge.OperationLogFilter{Actor: actor, StartDate: since}

	const pageSize = 500
	logs := make([]*corebridge.OperationLog, 0, limit)
	var total int64
	for offset := 0; offset < limit; offset += pageSize {
		page, t, err := svc.ListOperations(ctx, offset, pageSize, filter)
		if err != nil {
			response.InternalError(c, err.Error())
			return
		}
		total = t
		logs = append(logs, page...)
		if len(page) < pageSize {
			break
		}
	}
	if len(logs) > limit {
		logs = logs[:limit]
	}
	stats := aggregateAudit(logs, total)

	response.Success(c, map[string]any{
		"generated_at":      time.Now().UTC().Format(time.RFC3339),
		"window_days":       days,
		"since":             since,
		"actor":             actor,
		"scanned":           len(logs),
		"total":             total,
		"truncated":         int64(len(logs)) < total,
		"summary":           stats.Summary,
		"by_action":         stats.ByAction,
		"by_resource":       stats.ByResource,
		"by_status":         stats.ByStatus,
		"top_actors":        stats.TopActors,
		"denied_by_actor":   stats.DeniedByActor,
		"denied_by_project": stats.DeniedByProject,
		"daily_denials":     stats.DailyDenials,
	})
}

type auditAggregate struct {
	Summary         auditSummary
	ByAction        []auditCountItem
	ByResource      []auditCountItem
	ByStatus        []auditCountItem
	TopActors       []auditCountItem
	DeniedByActor   []auditCountItem
	DeniedByProject []auditCountItem
	DailyDenials    []auditDailyCount
}

// aggregateAudit 纯函数：把审计行聚合成复核视图（便于单测）。
func aggregateAudit(logs []*corebridge.OperationLog, total int64) auditAggregate {
	byAction := map[string]int{}
	byResource := map[string]int{}
	byStatus := map[string]int{}
	byActor := map[string]int{}
	deniedByActor := map[string]int{}
	deniedByProject := map[string]int{}
	dailyDenials := map[string]int{}
	actors := map[string]struct{}{}
	deniers := map[string]struct{}{}
	summary := auditSummary{Total: total}

	for _, l := range logs {
		if l == nil {
			continue
		}
		action := l.Action
		if action == "" {
			action = "unknown"
		}
		byAction[action]++
		resource := l.ResourceType
		if resource == "" {
			resource = "unknown"
		}
		byResource[resource]++
		status := l.Status
		if status == "" {
			status = "unknown"
		}
		byStatus[status]++
		if l.Actor != "" {
			byActor[l.Actor]++
			actors[l.Actor] = struct{}{}
		}
		if status == "failed" {
			summary.Failed++
		}
		switch action {
		case "authz.deny":
			summary.Denied++
			if l.Actor != "" {
				deniedByActor[l.Actor]++
				deniers[l.Actor] = struct{}{}
			}
			if m := auditProjectIDPattern.FindStringSubmatch(l.Detail); len(m) == 2 {
				deniedByProject[m[1]]++
			}
			dailyDenials[l.CreatedAt.UTC().Format("2006-01-02")]++
		case "auth.csrf_denied":
			summary.CSRFDenied++
		case "auth.login":
			if status == "failed" {
				summary.LoginFailures++
			}
		}
	}
	summary.SecurityEvents = summary.Denied + summary.CSRFDenied
	summary.DistinctActors = len(actors)
	summary.DistinctDeniers = len(deniers)

	return auditAggregate{
		Summary:         summary,
		ByAction:        topCounts(byAction, 20),
		ByResource:      topCounts(byResource, 20),
		ByStatus:        topCounts(byStatus, 5),
		TopActors:       topCounts(byActor, 10),
		DeniedByActor:   topCounts(deniedByActor, 10),
		DeniedByProject: topCounts(deniedByProject, 10),
		DailyDenials:    sortedDaily(dailyDenials),
	}
}

func topCounts(counts map[string]int, n int) []auditCountItem {
	items := make([]auditCountItem, 0, len(counts))
	for k, v := range counts {
		items = append(items, auditCountItem{Key: k, Count: v})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Key < items[j].Key
	})
	if len(items) > n {
		items = items[:n]
	}
	return items
}

func sortedDaily(counts map[string]int) []auditDailyCount {
	items := make([]auditDailyCount, 0, len(counts))
	for k, v := range counts {
		items = append(items, auditDailyCount{Date: k, Count: v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Date < items[j].Date })
	return items
}
