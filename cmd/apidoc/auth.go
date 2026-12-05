// 身份与会话（E1）的公开 API 契约。
//
// 路由是手写在 biz/router/custom.go 的「非 IDL 定义端点」，与 histsync/mirror 同属
// cmd/apidoc 的 addCustomPaths 归档地。字段名与 handler 的 json tag 对齐。
package main

// addAuthPaths 把身份与会话端点写进 OpenAPI。
func addAuthPaths(paths, schemas map[string]any) {
	schemas["AuthLoginRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"username", "password"},
		"properties": map[string]any{
			"username": map[string]any{"type": "string"},
			"password": map[string]any{"type": "string", "format": "password"},
		},
	}
	schemas["AuthMeResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":                   map[string]any{"type": "integer"},
			"username":             map[string]any{"type": "string"},
			"display_name":         map[string]any{"type": "string"},
			"email":                map[string]any{"type": "string"},
			"role":                 map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
			"source":               map[string]any{"type": "string"},
			"must_change_password": map[string]any{"type": "boolean"},
			"capabilities":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"projects": map[string]any{
				"type":        "object",
				"description": "项目 ID → 项目级角色（E2）",
				"additionalProperties": map[string]any{
					"type": "string", "enum": []string{"admin", "operator", "readonly"},
				},
			},
		},
	}
	schemas["AuthLoginResponse"] = map[string]any{
		"allOf": []any{
			map[string]any{"$ref": "#/components/schemas/AuthMeResponse"},
			map[string]any{"type": "object", "properties": map[string]any{
				"csrf_token": map[string]any{"type": "string"},
				"expires_at": map[string]any{"type": "string", "format": "date-time"},
			}},
		},
	}
	schemas["AuthChangePasswordRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"current_password", "new_password"},
		"properties": map[string]any{
			"current_password": map[string]any{"type": "string", "format": "password"},
			"new_password":     map[string]any{"type": "string", "format": "password"},
		},
	}
	schemas["AuthSession"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":           map[string]any{"type": "integer"},
			"current":      map[string]any{"type": "boolean"},
			"ip":           map[string]any{"type": "string"},
			"user_agent":   map[string]any{"type": "string"},
			"created_at":   map[string]any{"type": "string", "format": "date-time"},
			"last_seen_at": map[string]any{"type": "string", "format": "date-time"},
			"expires_at":   map[string]any{"type": "string", "format": "date-time"},
			"revoked_at":   map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["AuthSessionList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuthSession"}},
		},
	}
	schemas["AuthAPIKey"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":           map[string]any{"type": "integer"},
			"name":         map[string]any{"type": "string"},
			"prefix":       map[string]any{"type": "string"},
			"user_id":      map[string]any{"type": "integer"},
			"role":         map[string]any{"type": "string"},
			"expires_at":   map[string]any{"type": "string", "format": "date-time"},
			"last_used_at": map[string]any{"type": "string", "format": "date-time"},
			"revoked_at":   map[string]any{"type": "string", "format": "date-time"},
			"created_at":   map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["AuthAPIKeyCreateRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"name"},
		"properties": map[string]any{
			"user_id":    map[string]any{"type": "integer", "description": "管理员接口必填"},
			"name":       map[string]any{"type": "string"},
			"role":       map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
			"expires_at": map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["AuthAPIKeyCreateResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"key":       map[string]any{"$ref": "#/components/schemas/AuthAPIKey"},
			"plaintext": map[string]any{"type": "string", "description": "明文只出现一次"},
		},
	}
	schemas["AuthAPIKeyList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuthAPIKey"}},
		},
	}
	schemas["AuthUser"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":                   map[string]any{"type": "integer"},
			"username":             map[string]any{"type": "string"},
			"display_name":         map[string]any{"type": "string"},
			"email":                map[string]any{"type": "string"},
			"source":               map[string]any{"type": "string"},
			"role":                 map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
			"status":               map[string]any{"type": "string", "enum": []string{"active", "disabled"}},
			"must_change_password": map[string]any{"type": "boolean"},
			"last_login_at":        map[string]any{"type": "string", "format": "date-time"},
			"created_at":           map[string]any{"type": "string", "format": "date-time"},
		},
	}
	schemas["AuthUserList"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"list":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AuthUser"}},
			"total": map[string]any{"type": "integer"},
		},
	}
	schemas["AuthCreateUserRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"username", "password"},
		"properties": map[string]any{
			"username":             map[string]any{"type": "string"},
			"display_name":         map[string]any{"type": "string"},
			"email":                map[string]any{"type": "string"},
			"password":             map[string]any{"type": "string", "format": "password"},
			"role":                 map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
			"must_change_password": map[string]any{"type": "boolean"},
		},
	}
	schemas["AuthUpdateUserRequest"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"display_name": map[string]any{"type": "string"},
			"email":        map[string]any{"type": "string"},
		},
	}
	schemas["AuthSetRoleRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"role"},
		"properties": map[string]any{
			"role": map[string]any{"type": "string", "enum": []string{"admin", "operator", "readonly"}},
		},
	}
	schemas["AuthSetStatusRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"status"},
		"properties": map[string]any{
			"status": map[string]any{"type": "string", "enum": []string{"active", "disabled"}},
		},
	}
	schemas["AuthResetPasswordRequest"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"password": map[string]any{"type": "string", "format": "password", "description": "空则服务端生成"},
		},
	}
	schemas["AuthResetPasswordResponse"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"password": map[string]any{"type": "string", "description": "空 next 时返回的临时密码（只出现一次）"},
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
	okResp := map[string]any{"200": map[string]any{"description": "Success"}}
	idParam := map[string]any{
		"name": "id", "in": "path", "required": true,
		"schema": map[string]any{"type": "integer"},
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

	// 公共
	add("post", "/api/v1/auth/login", "账号登录", "Auth", "AuthLoginRequest", jsonResp("AuthLoginResponse"))

	// 自助
	add("get", "/api/v1/auth/me", "当前主体", "Auth", "", jsonResp("AuthMeResponse"))
	add("post", "/api/v1/auth/logout", "退出登录", "Auth", "", okResp)
	add("post", "/api/v1/auth/password", "修改密码", "Auth", "AuthChangePasswordRequest", okResp)
	add("get", "/api/v1/auth/sessions", "我的会话", "Auth", "", jsonResp("AuthSessionList"))
	add("post", "/api/v1/auth/sessions/{id}/revoke", "吊销我的会话", "Auth", "", okResp, idParam)
	add("get", "/api/v1/auth/keys", "我的 API Key", "Auth", "", jsonResp("AuthAPIKeyList"))
	add("post", "/api/v1/auth/keys", "创建我的 API Key", "Auth", "AuthAPIKeyCreateRequest", jsonResp("AuthAPIKeyCreateResponse"))
	add("post", "/api/v1/auth/keys/{id}/revoke", "吊销我的 API Key", "Auth", "", okResp, idParam)

	// 管理员：用户
	userQuery := []any{
		map[string]any{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer"}},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer"}},
		map[string]any{"name": "search", "in": "query", "schema": map[string]any{"type": "string"}},
		map[string]any{"name": "status", "in": "query", "schema": map[string]any{"type": "string"}},
	}
	add("get", "/api/v1/users", "用户列表", "Users", "", jsonResp("AuthUserList"), userQuery...)
	add("post", "/api/v1/users", "创建用户", "Users", "AuthCreateUserRequest", jsonResp("AuthUser"))
	add("patch", "/api/v1/users/{id}", "更新用户", "Users", "AuthUpdateUserRequest", jsonResp("AuthUser"), idParam)
	add("post", "/api/v1/users/{id}/role", "修改角色", "Users", "AuthSetRoleRequest", okResp, idParam)
	add("post", "/api/v1/users/{id}/status", "启用/停用", "Users", "AuthSetStatusRequest", okResp, idParam)
	add("post", "/api/v1/users/{id}/password/reset", "重置密码", "Users", "AuthResetPasswordRequest", jsonResp("AuthResetPasswordResponse"), idParam)
	add("get", "/api/v1/users/{id}/sessions", "查看用户会话", "Users", "", jsonResp("AuthSessionList"), idParam)
	add("post", "/api/v1/users/{id}/sessions/revoke-all", "全量吊销用户会话", "Users", "", okResp, idParam)

	// 管理员：API Key
	add("get", "/api/v1/api-keys", "全部 API Key", "Users", "", jsonResp("AuthAPIKeyList"),
		map[string]any{"name": "user_id", "in": "query", "schema": map[string]any{"type": "integer"}})
	add("post", "/api/v1/api-keys", "为指定用户创建 API Key", "Users", "AuthAPIKeyCreateRequest", jsonResp("AuthAPIKeyCreateResponse"))
	add("post", "/api/v1/api-keys/{id}/revoke", "吊销任意 API Key", "Users", "", okResp, idParam)
}
