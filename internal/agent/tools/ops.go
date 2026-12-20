package tools

import (
	"context"
	"encoding/json"
	"github.com/oekit/pkg/slicex"
	"time"

	"github.com/yi-nology/git-ferry-core/health"
	strutil "github.com/yi-nology/git-ferry-core/pkg/strutil"
	"github.com/yi-nology/git-ferry/internal/corebridge"
)

// ===== 同步健康评分(供 AI 解读) =====

type healthInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"返回条数,默认 10,最大 20"`
}

func (r *Registry) getSyncHealth(ctx context.Context, in healthInput) (string, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > pageLimit {
		limit = pageLimit
	}
	tasks, _, err := r.svc.ListTasks(ctx, "", 0, limit)
	if err != nil {
		return errJSON("查询任务失败", err), nil
	}
	type dimRow struct {
		Name   string   `json:"name"`
		Score  int      `json:"score"`
		Reason string   `json:"reason,omitempty"`
		Detail []string `json:"detail,omitempty"`
		Action string   `json:"action,omitempty"`
	}
	type row struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Score      int      `json:"score"`
		Level      string   `json:"level"`
		Issues     []string `json:"issues,omitempty"`
		Actions    []string `json:"actions,omitempty"`
		Dimensions []dimRow `json:"dimensions,omitempty"`
		// HistoryError 该任务的历史查询失败(非空 ⇒ 这个任务的健康分不可信:
		// 它是按"没有历史"保守打分的,不是按真实情况)。
		HistoryError string `json:"history_error,omitempty"`
	}
	now := time.Now()
	items := []row{}
	failures := []toolFailure{}
	for _, t := range tasks {
		facts := health.Facts{
			"has_name":          strutil.BoolFact(t.Name != ""),
			"has_cron":          strutil.BoolFact(t.Cron != ""),
			"cron":              t.Cron,
			"enabled":           strutil.BoolFact(t.Enabled),
			"git_force":         strutil.BoolFact(t.GitForce),
			"force_push_policy": t.ForcePushPolicy,
			"backup_enabled":    strutil.BoolFact(t.GitBundle),
			"sync_wiki":         strutil.BoolFact(t.SyncWiki),
		}
		runs, _, herr := r.svc.ListHistory(ctx, t.Key, 0, 10)
		historyErr := ""
		if herr == nil && len(runs) > 0 {
			// 快照映射用 core health 的**唯一实现** ⇒ 与 API 的健康评分同口径
			// (以前这里自己写一份,漏了 StepFails/RetryTotal/ErrorType 三条信号
			//  ⇒ AI 看到的健康分比运维在 API 看到的乐观)。
			for k, v := range health.CollectRunFacts(health.SnapshotsFromRuns(runs), now) {
				facts[k] = v
			}
		} else {
			// **查询失败 ≠ 从未执行**:以前两者走同一条 else 分支,
			// 报告写"从未执行",真相是"查不到" ⇒ 事实被说反了。
			// 分数仍按"没有历史"保守打分(fail-closed:宁可低不要高),
			// 但必须把失败本身报出来。
			if herr != nil {
				historyErr = herr.Error()
				failures = append(failures, toolFailure{Source: "history", TaskKey: t.Key, Error: herr.Error()})
			}
			facts["has_history"] = "false"
		}
		res := health.EvaluateDimensions(nil, facts)
		dims := make([]dimRow, 0, len(res.Dimensions))
		for _, d := range res.Dimensions {
			dims = append(dims, dimRow{
				Name: d.Name, Score: d.Score, Reason: d.Reason,
				Detail: d.Detail, Action: d.Action,
			})
		}
		items = append(items, row{
			Key: t.Key, Name: t.Name,
			Score: res.Score, Level: res.Level,
			Issues: issuesFromDims(res.Dimensions), Actions: actionsFromDims(res.Dimensions), Dimensions: dims,
			HistoryError: historyErr,
		})
	}
	return marshalJSON(map[string]any{
		"items":    items,
		"failures": failures,
		"legend": map[string]any{
			"dimensions": []string{"reliability", "freshness", "schedule", "safety", "completeness"},
			"levels":     []string{"gold", "silver", "bronze", "basic"},
			"note":       "score<60 的维度会出现在 issues；actions 为建议 CLI 动作",
		},
	}), nil
}

// ===== 仓库资产盘点(孤儿仓库) =====

type inventoryInput struct {
	_ struct{} `json:""`
}

func (r *Registry) getRepoInventory(ctx context.Context, _ inventoryInput) (string, error) {
	repos, _, err := r.svc.ListReposWithFilter(ctx, 0, pageLimit, &corebridge.RepoFilter{})
	if err != nil {
		return errJSON("查询仓库失败", err), nil
	}
	tasks, _, err := r.svc.ListTasks(ctx, "", 0, pageLimit)
	if err != nil {
		return errJSON("查询任务失败", err), nil
	}
	covered := map[string]bool{}
	for _, t := range tasks {
		if t.SourceRepoKey != "" {
			covered[t.SourceRepoKey] = true
		}
		if t.TargetRepoKey != "" {
			covered[t.TargetRepoKey] = true
		}
	}
	type item struct {
		Key      string `json:"key"`
		Name     string `json:"name"`
		HasTask  bool   `json:"has_task"`
		Coverage string `json:"coverage"`
	}
	items := []item{}
	orphans := 0
	for _, rp := range repos {
		has := covered[rp.Key]
		cov := "covered"
		if !has {
			cov = "no_task"
			orphans++
		}
		items = append(items, item{Key: rp.Key, Name: rp.Name, HasTask: has, Coverage: cov})
	}
	return marshalJSON(map[string]any{
		"items": items, "orphan_count": orphans, "total": len(items),
	}), nil
}

// ===== 危险:重试同步 =====

type retryRunInput struct {
	TaskKey string `json:"task_key" jsonschema:"要重试的同步任务 key"`
	Reason  string `json:"reason,omitempty" jsonschema:"重试原因,仅作说明"`
}

func (r *Registry) retrySyncRun(ctx context.Context, in retryRunInput) (string, error) {
	projectID, err := r.taskProjectID(ctx, in.TaskKey)
	if err != nil {
		return errJSON("解析任务项目归属失败", err), nil
	}
	return r.dangerGuardProject(ctx, "retry_sync_run", marshalJSON(in), projectID, func(ctx context.Context, args string) (string, error) {
		var in retryRunInput
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return marshalJSON(map[string]any{"status": "failed", "error": "参数解析失败: " + err.Error()}), nil
		}
		// 异步受理:理由同 run_task —— 同步执行分钟级,SSE 代理 60s 一掐
		// 会把执行连同 SSE 一起拦腰打断。
		if err := r.svc.RunTaskAsync(in.TaskKey, "ai_retry", nil); err != nil {
			return marshalJSON(map[string]any{"status": "failed", "error": "重试受理失败: " + err.Error()}), nil
		}
		return marshalJSON(map[string]any{
			"status": "accepted", "message": "重试已受理(异步执行),用 list_sync_history 查询结果",
			"task_key": in.TaskKey, "at": time.Now().Format(time.RFC3339),
		}), nil
	})
}

// ===== 统一待办队列 =====

type todoInput struct {
	MaxItems int `json:"max_items,omitempty" jsonschema:"最多返回条数,默认 20"`
}

// todoSourceFailure 记录一路数据源查询失败(哪个源、什么错)。
type todoSourceFailure struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

// getOpsTodo 汇总三类待办:健康分偏低 / 孤儿仓库 / RPO 超标。
//
// **子数据源失败必须显式暴露**(以前全是静默丢):
//   - 健康 / 孤儿两路走子工具,子工具失败时返回的是 `{"error": "..."}` 的 JSON,
//     **Go error 恒为 nil** ⇒ 以前 `json.Unmarshal` 不报错、Items 为空
//     ⇒ 子系统一挂,这一整类待办**无声消失**,调用方看到的是"没有待办";
//   - RPO 一路连 Go error 都被 `_`/未检查直接丢掉。
//
// ⇒ 现在任何一路失败都会记进 failures,并在输出里带上 partial + warning;
// 一条都没查到时额外给 message,避免"空列表"被当成"一切正常"。
func (r *Registry) getOpsTodo(ctx context.Context, in todoInput) (string, error) {
	limit := in.MaxItems
	if limit <= 0 {
		limit = 20
	}
	failures := []todoSourceFailure{}

	// ① 健康(子工具:错误编码在 JSON 里,Go error 恒为 nil)
	healthOut, err := r.getSyncHealth(ctx, healthInput{Limit: pageLimit})
	var healthParsed struct {
		Items []struct {
			Key     string   `json:"key"`
			Name    string   `json:"name"`
			Score   int      `json:"score"`
			Issues  []string `json:"issues"`
			Actions []string `json:"actions"`
			// HistoryError 该任务的历史查询失败 ⇒ 它的健康分是**保守打分**,
			// 不是真实健康度。
			HistoryError string `json:"history_error"`
		} `json:"items"`
		// Failures 健康维度内部的查询失败(逐任务)。
		Failures []struct {
			Source  string `json:"source"`
			TaskKey string `json:"task_key"`
			Error   string `json:"error"`
		} `json:"failures"`
	}
	if err != nil {
		failures = append(failures, todoSourceFailure{Source: "health", Error: err.Error()})
	} else if perr := parseToolPayload(healthOut, &healthParsed); perr != nil {
		failures = append(failures, todoSourceFailure{Source: "health", Error: perr.Error()})
	} else {
		// 健康维度内部的查询失败也要传上来,否则会被这里悄悄吃掉。
		for _, f := range healthParsed.Failures {
			failures = append(failures, todoSourceFailure{
				Source: "health/" + f.Source,
				Error:  f.Error + " (task " + f.TaskKey + ")",
			})
		}
	}

	todo := []map[string]any{}
	for _, h := range healthParsed.Items {
		if h.Score >= 60 {
			continue
		}
		pri := 2
		if h.Score < 40 {
			pri = 1
		}
		reason := ""
		if len(h.Issues) > 0 {
			reason = h.Issues[0]
		}
		// 历史查不到时,这个"健康分偏低"是**保守打分**的结果,不是真实健康度
		// ⇒ 说清楚,免得 AI 把它当成真故障去排查。
		if h.HistoryError != "" {
			reason = "健康分不可信(历史查询失败:" + h.HistoryError + ");可能虚低"
		}
		todo = append(todo, map[string]any{
			"id": "health:" + h.Key, "kind": "health", "priority": pri,
			"task_key": h.Key, "title": "健康分偏低:" + h.Key, "reason": reason,
			"actions": h.Actions,
		})
	}

	// ② 孤儿仓库(子工具:同样把错误编码在 JSON 里)
	invOut, invErr := r.getRepoInventory(ctx, inventoryInput{})
	var invParsed struct {
		Items []struct {
			Key      string `json:"key"`
			HasTask  bool   `json:"has_task"`
			Coverage string `json:"coverage"`
		} `json:"items"`
	}
	if invErr != nil {
		failures = append(failures, todoSourceFailure{Source: "inventory", Error: invErr.Error()})
	} else if perr := parseToolPayload(invOut, &invParsed); perr != nil {
		failures = append(failures, todoSourceFailure{Source: "inventory", Error: perr.Error()})
	}
	for _, it := range invParsed.Items {
		if it.HasTask {
			continue
		}
		todo = append(todo, map[string]any{
			"id": "orphan:" + it.Key, "kind": "orphan", "priority": 2,
			"repo_key": it.Key, "title": "仓库无同步任务覆盖",
		})
	}

	// ③ RPO
	rep, rerr := r.svc.RPOReport(86400)
	switch {
	case rerr != nil:
		failures = append(failures, todoSourceFailure{Source: "rpo", Error: rerr.Error()})
	case rep != nil:
		for mi := range rep.Metrics {
			m := &rep.Metrics[mi]
			if !m.RPOViolated {
				continue
			}
			todo = append(todo, map[string]any{
				"id": "rpo:" + m.TaskKey, "kind": "rpo", "priority": 1,
				"task_key": m.TaskKey, "title": "备份时效超标", "reason": m.RPOHuman,
			})
		}
	}

	// 排序收敛 slicex.Order(优先级升序=取负;id 作平局裁决——旧实现同优先级
	// 次序随输入排列漂移,输入重排不影响结果才是判据)。
	todo = slicex.Order(todo,
		func(m map[string]any) string {
			id, _ := m["id"].(string)
			return id
		},
		func(m map[string]any) int {
			p, _ := m["priority"].(int)
			return -p
		})
	// **截断要说出来**:total 是**截断前**的真实条数,returned 是实际返回条数。
	// 以前 total 报的是截断后的长度 ⇒ 模型看到"一共 20 条"却不知道还有更多。
	total := len(todo)
	truncated := false
	if len(todo) > limit {
		todo = todo[:limit]
		truncated = true
	}
	out := map[string]any{
		"items": todo, "total": total, "returned": len(todo),
		"legend": "priority 1=紧急 2=待处理; kind health|orphan|rpo",
	}
	if truncated {
		out["truncated"] = true
		out["notice"] = "待办条数超过 max_items,已截断;total 是截断前的真实条数"
	}
	if len(failures) > 0 {
		out["partial"] = true
		out["failures"] = failures
		out["warning"] = "部分数据源查询失败,本列表**不完整**:失败数据源对应的待办不在其中,不要据此断言「没有待办」"
		if len(todo) == 0 {
			out["message"] = "所有数据源均查询失败,无法给出待办清单(见 failures)"
		}
	}
	return marshalJSON(out), nil
}
