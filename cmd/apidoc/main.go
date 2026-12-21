// apidoc 解析 idl/*.thrift 生成 docs/openapi.json(OpenAPI 3.0),
// 服务端经 internal/pkg/swagger 内嵌 Swagger UI 消费该文件。
//
//	go run ./cmd/apidoc          # 生成 docs/openapi.json
//	make apidoc                  # 同上(Makefile target)
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------- Thrift IDL 解析 ----------

type thriftField struct {
	ID       int
	Name     string
	Type     string
	JSONName string // api.json 注解,缺省同 Name
	Query    string // api.query 注解
	Required bool
}

type thriftStruct struct {
	Name   string
	Fields []thriftField
}

type thriftMethod struct {
	Name       string
	ReturnType string
	ReqType    string
	HTTPMethod string // GET / POST
	Path       string
}

type thriftFile struct {
	Structs  map[string]*thriftStruct
	Services map[string][]thriftMethod
}

// parseThriftFile 用逐行解析提取 struct 和 service 定义。
// 覆盖项目 IDL 的全部语法:include、struct 基础类型/list/map、
// api.json/api.query/api.get/api.post 注解。
func parseThriftFile(path string) (*thriftFile, error) {
	data, err := os.ReadFile(path) //nolint:gosec // 路径来自命令行参数,由部署方控制
	if err != nil {
		return nil, err
	}
	tf := &thriftFile{
		Structs:  make(map[string]*thriftStruct),
		Services: make(map[string][]thriftMethod),
	}

	var (
		inStruct  bool
		curStruct *thriftStruct
		inService bool
		curSvc    string
	)

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") {
			continue
		}

		// include 行跳过,字段类型已带模块前缀无需展开
		if strings.HasPrefix(line, "include ") {
			continue
		}

		// struct 定义开始
		if strings.HasPrefix(line, "struct ") {
			name := strings.Fields(strings.TrimPrefix(line, "struct "))[0]
			name = strings.TrimSuffix(name, "{")
			curStruct = &thriftStruct{Name: name}
			inStruct = true
			continue
		}

		// struct 结束
		if inStruct && strings.HasPrefix(line, "}") {
			tf.Structs[curStruct.Name] = curStruct
			inStruct = false
			curStruct = nil
			continue
		}

		// struct 字段
		if inStruct {
			if f := parseField(line); f != nil {
				curStruct.Fields = append(curStruct.Fields, *f)
			}
			continue
		}

		// service 定义
		if strings.HasPrefix(line, "service ") {
			svcName := strings.Fields(strings.TrimPrefix(line, "service "))[0]
			svcName = strings.TrimSuffix(svcName, "{")
			curSvc = svcName
			inService = true
			continue
		}

		if inService && strings.HasPrefix(line, "}") {
			inService = false
			curSvc = ""
			continue
		}

		// service 方法
		if inService && curSvc != "" {
			if m := parseMethod(line); m != nil {
				tf.Services[curSvc] = append(tf.Services[curSvc], *m)
			}
		}
	}
	return tf, nil
}

// parseField 解析 struct 字段行,如:
//
//	1: string key (api.query="key")
//	2: list<repo.RepoInfo> list (api.json="list")
func parseField(line string) *thriftField {
	// 格式: ID: type name (annotations) [,]?
	// 简化: 找到第一个 ':' 后解析
	idx := strings.Index(line, ":")
	if idx < 0 {
		return nil
	}
	idStr := strings.TrimSpace(line[:idx])
	var id int
	if _, err := fmt.Sscanf(idStr, "%d", &id); err != nil {
		return nil
	}
	rest := strings.TrimSpace(line[idx+1:])

	// 分离注解部分
	var annotations string
	if annoStart := strings.Index(rest, "("); annoStart >= 0 {
		annotations = rest[annoStart:]
		rest = strings.TrimSpace(rest[:annoStart])
	}
	rest = strings.TrimSuffix(rest, ",")
	rest = strings.TrimSpace(rest)

	parts := strings.Fields(rest)
	if len(parts) < 2 {
		return nil
	}
	// thrift 的 optional 关键字:**类型在它后面**。
	//
	// 以前没处理 ⇒ "optional bool enabled" 被解析成 typ="optional"、name="bool",
	// 而类型落到未知分支 ⇒ OpenAPI 里所有 optional 字段都成了 "type":"string"
	// (optional bool 的 enabled/git_force/git_lfs/... 全被说成字符串)。
	// 契约在说谎 ⇒ 按它生成的客户端会把布尔字段发成字符串。
	if parts[0] == "optional" {
		parts = parts[1:]
		if len(parts) < 2 {
			return nil
		}
	}
	typ := parts[0]
	name := parts[1]
	if i := strings.Index(name, "("); i >= 0 {
		name = name[:i]
	}

	f := &thriftField{
		ID:       id,
		Name:     name,
		Type:     typ,
		JSONName: name, // 默认同字段名
	}

	// 解析 api.json 注解
	if annotations != "" {
		if jsonName := extractAnnotation(annotations, "api.json"); jsonName != "" {
			f.JSONName = jsonName
		}
		f.Query = extractAnnotation(annotations, "api.query")
	}

	return f
}

// parseMethod 解析 service 方法行,如:
//
//	repo.ListReposResp RepoList(1: repo.ListReposReq req) (api.get="/api/v1/repos")
func parseMethod(line string) *thriftMethod {
	// 提取 api.get/api.post 注解
	httpMethod := ""
	path := ""
	for _, anno := range []string{"api.get", "api.post"} {
		if val := extractAnnotation(line, anno); val != "" {
			switch anno {
			case "api.get":
				httpMethod = "GET"
			case "api.post":
				httpMethod = "POST"
			}
			path = strings.Trim(val, "\"")
		}
	}
	if httpMethod == "" || path == "" {
		return nil
	}

	// 提取返回类型和方法名: returnType MethodName(
	parenIdx := strings.Index(line, "(")
	if parenIdx < 0 {
		return nil
	}
	sig := strings.TrimSpace(line[:parenIdx])
	sigParts := strings.Fields(sig)
	if len(sigParts) < 2 {
		return nil
	}
	returnType := sigParts[0]
	methodName := sigParts[1]

	// 提取请求类型: (1: type name)
	reqType := ""
	if idx := strings.Index(line, "1: "); idx >= 0 {
		fields := strings.Fields(line[idx+3:])
		if len(fields) >= 1 {
			reqType = fields[0]
		}
	}

	return &thriftMethod{
		Name:       methodName,
		ReturnType: returnType,
		ReqType:    reqType,
		HTTPMethod: httpMethod,
		Path:       path,
	}
}

// extractAnnotation 从注解字符串中提取指定注解的值。
func extractAnnotation(s, key string) string {
	// 查找 key="value" 或 key='value'
	pattern := key + `="`
	idx := strings.Index(s, pattern)
	if idx < 0 {
		pattern = key + `='`
		idx = strings.Index(s, pattern)
		if idx < 0 {
			return ""
		}
	}
	start := idx + len(pattern)
	end := strings.Index(s[start:], s[start-1:start])
	if end < 0 {
		return ""
	}
	return s[start : start+end]
}

// ---------- OpenAPI 生成 ----------

// thriftToOpenAPIType 将 Thrift 类型映射为 OpenAPI 类型/格式。
func thriftToOpenAPIType(thriftType string, structs map[string]*thriftStruct) map[string]any {
	thriftType = strings.TrimSpace(thriftType)

	// list<T>
	if strings.HasPrefix(thriftType, "list<") {
		inner := strings.TrimSuffix(strings.TrimPrefix(thriftType, "list<"), ">")
		return map[string]any{"type": "array", "items": thriftToOpenAPIType(inner, structs)}
	}
	// map<K,V>
	if strings.HasPrefix(thriftType, "map<") {
		inner := strings.TrimSuffix(strings.TrimPrefix(thriftType, "map<"), ">")
		parts := strings.SplitN(inner, ",", 2)
		if len(parts) == 2 {
			return map[string]any{
				"type":                 "object",
				"additionalProperties": thriftToOpenAPIType(strings.TrimSpace(parts[1]), structs),
			}
		}
		return map[string]any{"type": "object"}
	}

	switch thriftType {
	case "string":
		return map[string]any{"type": "string"}
	case "i32":
		return map[string]any{"type": "integer", "format": "int32"}
	case "i64":
		return map[string]any{"type": "integer", "format": "int64"}
	case "bool":
		return map[string]any{"type": "boolean"}
	case "double":
		return map[string]any{"type": "number", "format": "double"}
	case "binary":
		return map[string]any{"type": "string", "format": "binary"}
	}

	// 自定义 struct:用 $ref 引用
	// 去掉模块前缀(如 repo.RepoInfo → RepoInfo)
	shortName := thriftType
	if idx := strings.LastIndex(thriftType, "."); idx >= 0 {
		shortName = thriftType[idx+1:]
	}
	if _, ok := structs[shortName]; ok {
		return map[string]any{"$ref": "#/components/schemas/" + shortName}
	}

	// 未知类型:当 string 处理
	return map[string]any{"type": "string"}
}

// structToSchema 将 thrift struct 转为 OpenAPI schema。
func structToSchema(ts *thriftStruct, structs map[string]*thriftStruct) map[string]any {
	props := make(map[string]any)
	for _, f := range ts.Fields {
		schema := thriftToOpenAPIType(f.Type, structs)
		// query 参数名可能与 JSON 名不同
		propName := f.JSONName
		if f.Query != "" {
			propName = f.Query
		}
		props[propName] = schema
	}
	return map[string]any{
		"type":       "object",
		"properties": props,
	}
}

func main() {
	idlDir := "idl"
	if len(os.Args) > 1 {
		idlDir = os.Args[1]
	}
	outPath := "docs/openapi.json"
	if len(os.Args) > 2 {
		outPath = os.Args[2]
	}

	// 解析所有 .thrift 文件
	entries, err := os.ReadDir(idlDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取 IDL 目录失败: %v\n", err)
		os.Exit(1)
	}

	// 合并所有文件的 struct 定义
	allStructs := make(map[string]*thriftStruct)
	var allMethods []thriftMethod

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".thrift") {
			continue
		}
		tf, err := parseThriftFile(filepath.Join(idlDir, entry.Name()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "解析 %s 失败: %v\n", entry.Name(), err)
			continue
		}
		for name, s := range tf.Structs {
			allStructs[name] = s
		}
		for _, methods := range tf.Services {
			allMethods = append(allMethods, methods...)
		}
	}

	// 构建 components/schemas
	schemas := make(map[string]any)
	for name, ts := range allStructs {
		if name == "Empty" {
			continue
		}
		schemas[name] = structToSchema(ts, allStructs)
	}

	// 构建 paths
	paths := make(map[string]any)
	for _, m := range allMethods {
		pathItem, ok := paths[m.Path].(map[string]any)
		if !ok {
			pathItem = make(map[string]any)
			paths[m.Path] = pathItem
		}

		// 构建 request body / parameters
		op := make(map[string]any)
		op["operationId"] = m.Name
		op["tags"] = []string{guessTag(m.Path)}

		reqType := m.ReqType
		if idx := strings.LastIndex(reqType, "."); idx >= 0 {
			reqType = reqType[idx+1:]
		}

		if m.HTTPMethod == "POST" {
			// POST: request body = ReqType struct
			schemaRef := thriftToOpenAPIType(reqType, allStructs)
			op["requestBody"] = map[string]any{
				"required": true,
				"content": map[string]any{
					"application/json": map[string]any{"schema": schemaRef},
				},
			}
		} else {
			// GET: query parameters from ReqType fields
			if ts, ok := allStructs[reqType]; ok {
				var params []map[string]any
				for _, f := range ts.Fields {
					propName := f.Query
					if propName == "" {
						propName = f.JSONName
					}
					schema := thriftToOpenAPIType(f.Type, allStructs)
					params = append(params, map[string]any{
						"name":     propName,
						"in":       "query",
						"schema":   schema,
						"required": false,
					})
				}
				if len(params) > 0 {
					op["parameters"] = params
				}
			}
		}

		// 构建响应
		respType := m.ReturnType
		if idx := strings.LastIndex(respType, "."); idx >= 0 {
			respType = respType[idx+1:]
		}
		respSchema := thriftToOpenAPIType(respType, allStructs)
		op["responses"] = map[string]any{
			"200": map[string]any{
				"description": "Success",
				"content": map[string]any{
					"application/json": map[string]any{"schema": respSchema},
				},
			},
		}

		lowerMethod := strings.ToLower(m.HTTPMethod)
		pathItem[lowerMethod] = op
	}

	// 手动追加自定义路由(非 IDL 定义)
	addCustomPaths(paths, schemas)

	// 排序 paths key
	pathKeys := make([]string, 0, len(paths))
	for k := range paths {
		pathKeys = append(pathKeys, k)
	}
	sort.Strings(pathKeys)
	sortedPaths := make(map[string]any)
	for _, k := range pathKeys {
		sortedPaths[k] = paths[k]
	}

	// 组装 OpenAPI 3.0 spec
	spec := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "GitFerry API",
			"description": "GitFerry:多平台 Git 同步/镜像/备份 + AI 运维助手。认证方式:请求头 X-API-Key。",
			"version":     "1.15.0",
		},
		"servers": []map[string]any{
			{"url": "http://localhost:8890", "description": "本地开发"},
		},
		"paths": sortedPaths,
		"components": map[string]any{
			"schemas":         schemas,
			"securitySchemes": map[string]any{"ApiKeyAuth": map[string]any{"type": "apiKey", "in": "header", "name": "X-API-Key"}},
		},
		"security": []map[string]any{{"ApiKeyAuth": []any{}}},
	}

	out, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "序列化 OpenAPI 失败: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil { //nolint:gosec // 路径来自命令行参数,由部署方控制
		fmt.Fprintf(os.Stderr, "创建输出目录失败: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(outPath, out, 0o600); err != nil { //nolint:gosec // 同上
		fmt.Fprintf(os.Stderr, "写入 %s 失败: %v\n", outPath, err)
		os.Exit(1)
	}
	fmt.Printf(">> 生成 %s(paths=%d, schemas=%d)\n", outPath, len(sortedPaths), len(schemas))
}

// guessTag 从路径推断 API 标签(分组名)。
func guessTag(path string) string {
	switch {
	case strings.Contains(path, "/repos"):
		return "Repo"
	case strings.Contains(path, "/sync/"):
		return "SyncTask"
	case strings.Contains(path, "/webhook/"):
		return "Webhook"
	case strings.Contains(path, "/logs/"):
		return "OperationLog"
	case strings.Contains(path, "/platform"):
		return "Platform"
	case strings.Contains(path, "/system"):
		return "System"
	case strings.Contains(path, "/mirror"):
		return "Mirror"
	case strings.Contains(path, "/ai/"):
		return "AI"
	default:
		return "Other"
	}
}

// mergePathMethod 把一个方法挂到路径条目上,**已存在的其它方法保留**。
//
// 为什么要它:同一路径常常有多个方法(列表 GET + 创建 POST)。
// 直接 `paths[p] = map[...]{...}` 是**整条覆盖** —— 后写的那个方法会把
// 先写的方法**整个抹掉**(实测 GET /api/v1/ops/templates 从契约里消失),
// 于是调用方按契约调用得到 404。
func mergePathMethod(existing any, method string, op map[string]any) map[string]any {
	item, _ := existing.(map[string]any)
	if item == nil {
		item = map[string]any{}
	}
	item[method] = op
	return item
}

// addCustomPaths 追加非 IDL 定义的端点(AI/Mirror/Health/Webhook receive/HistorySync)。
func addCustomPaths(paths, schemas map[string]any) {
	// Health
	paths["/health"] = map[string]any{
		"get": map[string]any{
			"tags":    []string{"Health"},
			"summary": "健康检查(DB/Redis/Service)",
			"responses": map[string]any{
				"200": map[string]any{"description": "所有依赖正常"},
				"503": map[string]any{"description": "有依赖不可用"},
			},
		},
	}
	paths["/ping"] = map[string]any{
		"get": map[string]any{
			"tags": []string{"Health"}, "summary": "探活",
			"responses": map[string]any{"200": map[string]any{"description": "OK"}},
		},
	}
	// Webhook receive
	paths["/api/webhook/receive/{repoKey}"] = map[string]any{
		"post": map[string]any{
			"tags": []string{"Webhook"}, "summary": "接收平台 Webhook",
			"parameters": []map[string]any{
				{"name": "repoKey", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
			},
			"requestBody": map[string]any{
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}},
			},
			"responses": map[string]any{
				"200": map[string]any{"description": "接收成功"},
				"401": map[string]any{"description": "签名验证失败"},
				"429": map[string]any{"description": "速率限制"},
			},
		},
	}
	// AI
	paths["/api/v1/ai/status"] = map[string]any{
		"get": map[string]any{
			"tags": []string{"AI"}, "summary": "AI 助手状态",
			"responses": map[string]any{
				"200": map[string]any{"description": "AI 已启用"},
				"501": map[string]any{"description": "AI 未启用"},
			},
		},
	}
	// 会话执行轨迹(八问):进程内存态,重启即清(found=false 时空报告)。
	paths["/api/v1/ai/trace"] = map[string]any{
		"get": map[string]any{
			"tags":    []string{"AI"},
			"summary": "会话执行轨迹(八问)",
			"description": "Run 数 / 最慢工具 / 失败清单 / 暂停原因 / 终态错误 / Token 用量。" +
				"数据源是进程内存投影:重启后 run_count=0(不落库);外部 ACP 后端无此面(501)。",
			"parameters": []map[string]any{{
				"name": "session_id", "in": "query", "required": true,
				"schema":      map[string]any{"type": "string"},
				"description": "会话 ID",
			}},
			"responses": map[string]any{
				"200": map[string]any{"description": "轨迹报告(found=false 表示本进程无执行记录)"},
				"400": map[string]any{"description": "session_id 缺失"},
				"401": map[string]any{"description": "未认证"},
				"501": map[string]any{"description": "AI 未启用或后端不支持轨迹查询"},
			},
		},
	}
	// 外部 agent 委派是**异步**的(确认后立刻返回任务 ID)⇒ 前端轮询取结果。
	paths["/api/v1/ai/delegate/{task_id}"] = map[string]any{
		"get": map[string]any{
			"tags":    []string{"AI"},
			"summary": "查外部 agent 委派任务状态",
			"parameters": []map[string]any{{
				"name": "task_id", "in": "path", "required": true,
				"schema":      map[string]any{"type": "string"},
				"description": "委派任务 ID(ai_code_delegate 返回)",
			}},
			"responses": map[string]any{
				"200": map[string]any{"description": "任务状态(running|done|failed)"},
				"404": map[string]any{"description": "任务不存在或已过期"},
			},
		},
	}
	// 会话取消(跨副本,cluster 形态):取消信号落 PG,worker(可能在另一副本)
	// 在安全点收场;单机形态 501 cancel_unsupported。路由挂 WriteGuard。
	paths["/api/v1/ai/session/cancel"] = map[string]any{
		"post": map[string]any{
			"tags":        []string{"AI"},
			"summary":     "取消 AI 会话(跨副本)",
			"description": "cluster 形态:取消信号落 PG,worker 在安全点收场;单机形态返回 501 cancel_unsupported。需写权限。",
			"parameters": []map[string]any{{
				"name": "session_id", "in": "query", "required": true,
				"schema":      map[string]any{"type": "string"},
				"description": "会话 ID",
			}},
			"responses": map[string]any{
				"200": map[string]any{"description": "已受理(session_id/cancelled)"},
				"403": map[string]any{"description": "无写权限"},
				"501": map[string]any{"description": "ai_disabled 或 cancel_unsupported(单机形态)"},
			},
		},
	}
	paths["/api/v1/ai/chat"] = map[string]any{
		"post": map[string]any{
			"tags":        []string{"AI"},
			"summary":     "AI 对话(SSE 流式)",
			"description": "POST SSE 流式响应。事件: start → delta*/tool_start/tool_end/tool_confirm → done|error。危险操作需前端确认卡。",
			"requestBody": map[string]any{
				"content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"session_id": map[string]any{"type": "string", "description": "会话 ID(空=新建)"},
							"message":    map[string]any{"type": "string", "description": "用户消息"},
							"confirmed_tool_call": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"tool":  map[string]any{"type": "string"},
									"token": map[string]any{"type": "string", "description": "tool_confirm 返回的确认令牌"},
								},
							},
						},
					},
				}},
			},
			"responses": map[string]any{
				"200": map[string]any{"description": "SSE 流", "content": map[string]any{"text/event-stream": map[string]any{}}},
				"401": map[string]any{"description": "未认证"},
				"429": map[string]any{"description": "并发上限"},
				"501": map[string]any{"description": "AI 未启用"},
			},
		},
	}
	// Mirror:完整的镜像中心契约在 mirror.go(addMirrorPaths)里逐条声明。
	//
	// **这里不要再声明通用条目**:曾经在这里给
	// /api/v1/mirror/{channels,runs,targets} 三个路径统一挂上 get+post,
	// 而实际只注册了 /api/v1/mirror/channels(GET/POST)——
	// /api/v1/mirror/runs 与 /api/v1/mirror/targets **根本不存在**,
	// 却在契约里写着 get+post ⇒ 调用方照契约调用得到 404/405(契约说谎)。
	//
	// Ops:灾备 / 元数据 / 生命周期 / 治理
	//
	// **同名路径必须合并而不是覆盖**:下面 opsGET 与 opsPOST 都含
	// /api/v1/ops/templates(列表 GET / 创建 POST),若整条路径赋值,
	// 后一个循环会把前一个的方法**整个抹掉**(实测 GET /ops/templates 从契约里消失)。
	opsGET := []struct{ path, summary string }{
		{"/api/v1/ops/health-score", "健康评分"},
		{"/api/v1/ops/todo", "统一待办队列"},
		{"/api/v1/ops/repo-files", "workdir 文件浏览(救援)"},
		{"/api/v1/ops/overview", "系统概览"},
		{"/api/v1/ops/trends", "同步成功率/耗时趋势"},
		{"/api/v1/ops/force-push-approvals", "force-push 审批列表"},
		{"/api/v1/ops/audit-report", "审计导出"},
		{"/api/v1/ops/audit-chain/verify", "审计哈希链校验"},
		{"/api/v1/ops/rbac", "当前角色与权限"},
		{"/api/v1/ops/inventory", "资产盘点"},
		{"/api/v1/ops/bundles", "冷备 bundle 列表"},
		{"/api/v1/ops/reconcile", "单任务跨平台对账"},
		{"/api/v1/ops/reconcile/results", "对账结果列表(默认只列漂移)"},
		{"/api/v1/ops/recovery-points", "恢复点索引"},
		{"/api/v1/ops/policies/export", "任务策略导出(确定性 JSON)"},
		{"/api/v1/ops/bundles/verify", "校验 bundle"},
		{"/api/v1/ops/dr-drill/history", "灾备演练历史"},
		{"/api/v1/ops/dr-drill/export", "灾备演练历史导出"},
		{"/api/v1/ops/dr-drill/chain/verify", "演练哈希链校验"},
		{"/api/v1/ops/dr-dashboard", "恢复就绪度一次取回(core DRDashboard 契约)"},
		{"/api/v1/ops/dr-schedules", "演练计划列表"},
		{"/api/v1/ops/policy-scopes", "策略层列表(统一策略引擎)"},
		{"/api/v1/ops/policy-evaluations", "策略评估留痕审计"},
		{"/api/v1/ops/deliveries/health", "投递闭环健康(pending/exhausted/stalled)"},
		{"/api/v1/ops/run-attempts", "运行尝试历史(按 run 反查)"},
		{"/api/v1/ops/task-attempts", "按任务聚合的尝试历史(作业清理后仍可查)"},
		{"/api/v1/ops/distribution", "分发组列表"},
		{"/api/v1/ops/distribution/status", "分发组聚合状态(一次返回全组)"},
		{"/api/v1/ops/backup-manifest/verify", "冷备完整性校验"},
		{"/api/v1/ops/rpo", "RPO/RTO 报告"},
		{"/api/v1/ops/metadata-backups", "元数据快照列表"},
		{"/api/v1/ops/diagnose", "失败执行诊断"},
		{"/api/v1/ops/templates", "策略模板列表"},
		{"/api/v1/ops/issues-export", "Issues 导出"},
	}
	for _, op := range opsGET {
		paths[op.path] = mergePathMethod(paths[op.path], "get", map[string]any{
			"tags": []string{"Ops"}, "summary": op.summary,
			"responses": map[string]any{"200": map[string]any{"description": "Success"}},
		})
	}
	opsPOST := []struct{ path, summary string }{
		{"/api/v1/ops/policies/apply", "策略回放(单任务失败不中断)"},
		{"/api/v1/ops/metadata-migrate", "元数据迁移(Issue/PR,dry-run 盘点)"},
		{"/api/v1/ops/dr-drill", "灾备演练(单/批)"},
		{"/api/v1/ops/dr-schedules", "创建/更新演练计划"},
		{"/api/v1/ops/dr-schedules/delete", "删除演练计划"},
		{"/api/v1/ops/dr-schedules/set-enabled", "演练计划启停"},
		{"/api/v1/ops/policy-scopes", "创建/更新策略层(version 递增)"},
		{"/api/v1/ops/policy-scopes/delete", "删除策略层"},
		{"/api/v1/ops/policy-preview", "策略评估预览(干跑)"},
		{"/api/v1/ops/deliveries/reset-exhausted", "人工处置重置超预算投递"},
		{"/api/v1/ops/distribution", "创建分发组(一次操作展开成员任务)"},
		{"/api/v1/ops/distribution/delete", "删除分发组(成员任务解绑保留)"},
		{"/api/v1/ops/distribution/target", "分发组追加目标(增量扩拓扑)"},
		{"/api/v1/ops/backup-manifest", "生成 Merkle 完整性清单"},
		{"/api/v1/ops/metadata-backup", "元数据/资产快照"},
		{"/api/v1/ops/metadata-restore", "元数据回灌(admin,默认 dry-run)"},
		{"/api/v1/ops/gists-backup", "Gists 备份"},
		{"/api/v1/ops/auto-discover", "平台自动发现"},
		{"/api/v1/ops/drift", "漂移检测"},
		{"/api/v1/ops/backup-cleanup", "过期冷备清理(admin)"},
		{"/api/v1/ops/bundles/restore", "从冷备恢复(admin)"},
		{"/api/v1/ops/rebuild", "一键重建(admin)"},
		{"/api/v1/ops/migration", "GitHub Migration 归档(admin)"},
		{"/api/v1/ops/sync-platform", "过滤导入平台仓库"},
		{"/api/v1/ops/deploy-key", "生成部署密钥(admin)"},
		{"/api/v1/ops/retry", "重试失败执行"},
		{"/api/v1/ops/retry-batch", "批量重试"},
		{"/api/v1/ops/templates", "创建策略模板"},
		{"/api/v1/ops/templates/apply", "应用策略模板(admin)"},
		{"/api/v1/ops/templates/delete", "删除策略模板(admin)"},
		{"/api/v1/ops/templates/preview", "策略模板预览(将要改动什么)"},
		// 下面三个**实际注册的是 POST**;契约里曾写成 GET ⇒ 照契约调用得到 404/405。
		{"/api/v1/ops/resolve-org-target", "org 映射目标解析"},
		{"/api/v1/ops/import-public-org", "导入公共组织公开仓"},
		{"/api/v1/ops/push-backup", "备份远端推送(github/gitlab)"},
		{"/api/v1/ops/import-starred", "导入已加星仓库"},
		{"/api/v1/ops/org-mirror", "按 org 策略批量建镜像通道"},
		{"/api/v1/ops/force-push-approvals", "申请 force-push 审批"},
		{"/api/v1/ops/force-push-approvals/approve", "放行 force-push 审批(admin)"},
		{"/api/v1/ops/force-push-approvals/revoke", "撤销 force-push 审批(admin)"},
	}
	for _, op := range opsPOST {
		paths[op.path] = mergePathMethod(paths[op.path], "post", map[string]any{
			"tags": []string{"Ops"}, "summary": op.summary,
			"requestBody": map[string]any{
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}},
			},
			"responses": map[string]any{"200": map[string]any{"description": "Success"}},
		})
	}

	// AI 配置(路由在 biz/router/custom.go 的 ai 组里注册)。
	//
	// 之前契约里只有 status/chat,config 与 models **没进契约** ⇒
	// spec 驱动的客户端看不到 AI 配置面。
	aiOps := []struct {
		method, path, summary string
	}{
		{"get", "/api/v1/ai/config", "读取 AI 配置"},
		{"post", "/api/v1/ai/config", "更新 AI 配置"},
		{"post", "/api/v1/ai/config/test", "测试 AI 配置连通性"},
		// POST(不是 GET):api_key 走 body 而不是 query —— query 会进浏览器历史 /
		// Referer / 反向代理 access log ⇒ 密钥泄漏。
		{"post", "/api/v1/ai/models", "列出可用模型"},
	}
	for _, op := range aiOps {
		paths[op.path] = mergePathMethod(paths[op.path], op.method, map[string]any{
			"tags": []string{"AI"}, "summary": op.summary,
			"responses": map[string]any{"200": map[string]any{"description": "Success"}},
		})
	}

	// 历史同步(histsync):路由同样是手写的(见 biz/router/git_sync/git_sync.go),
	// 但请求/响应结构比上面那些精细,单独在 histsync.go 里声明。
	addHistorySyncPaths(paths, schemas)
	// 镜像中心:同样是「非 IDL 定义端点」(路由手写),契约在 cmd/apidoc/mirror.go。
	addMirrorPaths(paths, schemas)
	// 身份与会话（E1）：路由手写在 biz/router/custom.go。
	addAuthPaths(paths, schemas)
	// 项目作用域（E2）：项目/用户组/项目授权同样手写在 custom.go。
	addProjectPaths(paths, schemas)
}
