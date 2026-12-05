// 项目作用域（E2）的公开 API 契约。
//
// 路由手写在 biz/router/custom.go（非 IDL 端点），字段名与 handler 的
// json tag 对齐；改路由/字段时同步这里并重新 make apidoc。
package main

// addProjectPaths 把项目/用户组/项目授权端点写进 OpenAPI。
func addProjectPaths(paths, schemas map[string]any) {
	schemas["Project"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":          map[string]any{"type": "integer"},
			"key":         map[string]any{"type": "string"},
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"status":      map[string]any{"type": "string", "enum": []string{"active", "archived"}},
			"created_by":  map[string]any{"type": "integer"},
			"created_at":  map[string]any{"type": "string", "format": "date-time"},
			"updated_at":  map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["ProjectList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Project"}},
		},
	}
	schemas["ProjectCreateRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"key"},
		"properties": map[string]any{
			"key":         map[string]any{"type": "string", "description": "[a-z0-9][a-z0-9-]{1,62}，default 保留"},
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
		},
	}
	schemas["ProjectUpdateRequest"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"status":      map[string]any{"type": "string", "enum": []string{"active", "archived"}},
		},
	}
	schemas["Group"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":          map[string]any{"type": "integer"},
			"key":         map[string]any{"type": "string"},
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"created_by":  map[string]any{"type": "integer"},
			"created_at":  map[string]any{"type": "string", "format": "date-time"},
			"updated_at":  map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["GroupList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Group"}},
		},
	}
	schemas["GroupRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"key"},
		"properties": map[string]any{
			"key":         map[string]any{"type": "string"},
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
		},
	}
	schemas["GroupMemberRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"user_id"},
		"properties": map[string]any{
			"user_id": map[string]any{"type": "integer"},
		},
	}
	schemas["GroupMemberList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuthUser"}},
		},
	}
	schemas["ProjectGrant"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":           map[string]any{"type": "integer"},
			"subject_type": map[string]any{"type": "string", "enum": []string{"user", "group"}},
			"subject_id":   map[string]any{"type": "integer"},
			"project_id":   map[string]any{"type": "integer"},
			"role":         map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
			"created_by":   map[string]any{"type": "integer"},
			"created_at":   map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["ProjectGrantList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ProjectGrant"}},
		},
	}
	schemas["ProjectGrantRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"subject_type", "subject_id", "role"},
		"properties": map[string]any{
			"subject_type": map[string]any{"type": "string", "enum": []string{"user", "group"}},
			"subject_id":   map[string]any{"type": "integer"},
			"role":         map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
		},
	}

	schemas["DirectoryUser"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":           map[string]any{"type": "integer"},
			"username":     map[string]any{"type": "string"},
			"display_name": map[string]any{"type": "string"},
		},
	}
	schemas["DirectoryUserList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/DirectoryUser"}},
			"total": map[string]any{"type": "integer"},
		},
	}

	schemas["MoveResourceRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"resource_type", "identifier", "target_project_id"},
		"properties": map[string]any{
			"resource_type": map[string]any{
				"type": "string",
				"enum": []string{"task", "repo", "mirror_channel", "history_channel", "webhook_rule"},
			},
			"identifier":        map[string]any{"type": "string", "description": "task/repo 用 key；通道/规则用数字 ID"},
			"target_project_id": map[string]any{"type": "integer"},
		},
	}

	schemas["MoveResourceResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"resource_type":     map[string]any{"type": "string"},
			"identifier":        map[string]any{"type": "string"},
			"source_project_id": map[string]any{"type": "integer"},
			"target_project_id": map[string]any{"type": "integer"},
		},
	}

	schemas["AccessReviewResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"generated_at": map[string]any{"type": "string", "format": "date-time"},
			"total_users":  map[string]any{"type": "integer"},
			"truncated":    map[string]any{"type": "boolean"},
			"summary": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"users":                       map[string]any{"type": "integer"},
					"active_users":                map[string]any{"type": "integer"},
					"global_admins":               map[string]any{"type": "integer"},
					"project_grants":              map[string]any{"type": "integer"},
					"projects":                    map[string]any{"type": "integer"},
					"active_api_keys":             map[string]any{"type": "integer"},
					"users_without_explicit_role": map[string]any{"type": "integer"},
				},
			},
			"users":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"projects": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"grants":   map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
		},
	}

	schemas["AuditStatsResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"generated_at": map[string]any{"type": "string", "format": "date-time"},
			"window_days":  map[string]any{"type": "integer"},
			"since":        map[string]any{"type": "string"},
			"actor":        map[string]any{"type": "string"},
			"scanned":      map[string]any{"type": "integer"},
			"total":        map[string]any{"type": "integer"},
			"truncated":    map[string]any{"type": "boolean"},
			"summary": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"total":            map[string]any{"type": "integer"},
					"denied":           map[string]any{"type": "integer"},
					"failed":           map[string]any{"type": "integer"},
					"login_failures":   map[string]any{"type": "integer"},
					"csrf_denied":      map[string]any{"type": "integer"},
					"security_events":  map[string]any{"type": "integer"},
					"distinct_actors":  map[string]any{"type": "integer"},
					"distinct_deniers": map[string]any{"type": "integer"},
				},
			},
			"by_action":         map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"by_resource":       map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"by_status":         map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"top_actors":        map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"denied_by_actor":   map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"denied_by_project": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuditCount"}},
			"daily_denials":     map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"date": map[string]any{"type": "string"}, "count": map[string]any{"type": "integer"}}}},
		},
	}
	schemas["AuditCount"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"key":   map[string]any{"type": "string"},
			"count": map[string]any{"type": "integer"},
		},
	}

	jsonResp := func(ref string) map[string]any {
		return map[string]any{
			"200": map[string]any{
				"description": "Success",
				"content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/" + ref},
				}},
			},
		}
	}
	createdResp := func(ref string) map[string]any {
		return map[string]any{
			"201": map[string]any{
				"description": "Created",
				"content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/" + ref},
				}},
			},
		}
	}
	okResp := map[string]any{"200": map[string]any{"description": "Success"}}
	noContentResp := map[string]any{"204": map[string]any{"description": "No Content"}}
	pathID := func(name string) map[string]any {
		return map[string]any{
			"name": name, "in": "path", "required": true,
			"schema": map[string]any{"type": "integer"},
		}
	}
	add := func(method, path, summary, tag string, body string, responses map[string]any, params ...any) {
		op := map[string]any{
			"tags": []string{tag}, "summary": summary,
			"responses": responses,
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if body != "" {
			op["requestBody"] = map[string]any{
				"required": true,
				"content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/" + body},
				}},
			}
		}
		paths[path] = mergePathMethod(paths[path], method, op)
	}

	// 项目
	add("get", "/api/v1/projects", "项目列表", "Projects", "", jsonResp("ProjectList"))
	add("post", "/api/v1/projects", "新建项目（全局管理员）", "Projects", "ProjectCreateRequest", createdResp("Project"))
	add("post", "/api/v1/projects/{id}/update", "更新/归档项目（全局管理员）", "Projects", "ProjectUpdateRequest", jsonResp("Project"), pathID("id"))

	// 项目授权
	add("get", "/api/v1/projects/{id}/grants", "项目授权列表（项目 admin+）", "Projects", "", jsonResp("ProjectGrantList"), pathID("id"))
	add("post", "/api/v1/projects/{id}/grants", "授予项目角色（项目 admin+）", "Projects", "ProjectGrantRequest", createdResp("ProjectGrant"), pathID("id"))
	add("post", "/api/v1/projects/{id}/grants/{grantId}/delete", "撤销项目授权（项目 admin+）", "Projects", "", noContentResp, pathID("id"), pathID("grantId"))
	add("post", "/api/v1/projects/{id}/move", "搬迁项目资源（源/目标均需 manage）", "Projects", "MoveResourceRequest", jsonResp("MoveResourceResponse"), pathID("id"))

	// 用户组
	add("get", "/api/v1/groups", "用户组列表", "Groups", "", jsonResp("GroupList"))
	add("post", "/api/v1/groups", "新建用户组（全局管理员）", "Groups", "GroupRequest", createdResp("Group"))
	add("post", "/api/v1/groups/{id}/update", "更新用户组（全局管理员）", "Groups", "GroupRequest", jsonResp("Group"), pathID("id"))
	add("post", "/api/v1/groups/{id}/delete", "删除用户组（全局管理员）", "Groups", "", noContentResp, pathID("id"))
	add("get", "/api/v1/groups/{id}/members", "组成员", "Groups", "", jsonResp("GroupMemberList"), pathID("id"))
	add("post", "/api/v1/groups/{id}/members", "添加组成员（全局管理员）", "Groups", "GroupMemberRequest", okResp, pathID("id"))
	add("post", "/api/v1/groups/{id}/members/delete", "移除组成员（全局管理员）", "Groups", "GroupMemberRequest", okResp, pathID("id"))

	// 用户目录（任意已认证用户；项目 admin 选授权主体用）
	add("get", "/api/v1/directory/users", "可授权用户目录", "Users", "", jsonResp("DirectoryUserList"),
		map[string]any{"name": "search", "in": "query", "schema": map[string]any{"type": "string"}})

	// E3 访问复核
	add("get", "/api/v1/ops/access-review", "访问复核报告（全局 admin）", "Ops", "", jsonResp("AccessReviewResponse"),
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer"}})

	// E3 审计统计
	add("get", "/api/v1/ops/audit-stats", "审计统计（拒绝/失败/安全事件，全局 admin）", "Ops", "", jsonResp("AuditStatsResponse"),
		map[string]any{"name": "days", "in": "query", "schema": map[string]any{"type": "integer"}},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer"}},
		map[string]any{"name": "actor", "in": "query", "schema": map[string]any{"type": "string"}})
}
