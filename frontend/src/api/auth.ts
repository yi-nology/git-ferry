import axios from 'axios'

/**
 * 认证域 API。独立 axios 实例，避免与全局 http 的拦截器形成模块环
 * （store → api/auth → http → store）。
 */
const client = axios.create({
  baseURL: '/api/v1',
  timeout: 30000,
  withCredentials: true,
  headers: { 'Content-Type': 'application/json' },
})

function readCookie(name: string): string {
  const m = document.cookie.match(new RegExp('(?:^|; )' + name + '=([^;]*)'))
  return m ? decodeURIComponent(m[1]) : ''
}

// 认证域请求同样要带 CSRF（会话模式）或 API Key（兼容模式）；
// 本实例独立于全局 http，不能依赖它的拦截器。
client.interceptors.request.use((config) => {
  const method = (config.method || 'get').toUpperCase()
  if (method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS') {
    const csrf = readCookie('gf_csrf')
    if (csrf) config.headers['X-CSRF-Token'] = csrf
  }
  const key = typeof localStorage !== 'undefined' ? localStorage.getItem('git-sync-api-key') : ''
  if (key) config.headers['X-API-Key'] = key
  return config
})

function unwrap<T>(response: { data: any }): T {
  const body = response.data
  if (body && typeof body === 'object' && 'code' in body && 'data' in body) {
    if (body.code >= 200 && body.code < 300) return body.data as T
    throw new Error(body.message || '请求失败')
  }
  return body as T
}

export interface AuthUser {
  id: number
  username: string
  display_name: string
  email?: string
  role: 'admin' | 'operator' | 'readonly'
  source: string
  must_change_password: boolean
  capabilities: string[]
  /** 项目级角色（E2）：项目 ID → 角色。全局 admin 不在此列也可写所有项目。 */
  projects?: Record<string, 'admin' | 'operator' | 'readonly'>
}

export interface LoginResult extends AuthUser {
  csrf_token: string
  expires_at: string
}

export interface SessionItem {
  id: number
  current: boolean
  ip: string
  user_agent: string
  created_at: string
  last_seen_at: string
  expires_at: string
  revoked_at?: string
}

export interface APIKeyItem {
  id: number
  name: string
  prefix: string
  user_id: number
  role: string
  expires_at?: string
  last_used_at?: string
  revoked_at?: string
  created_at: string
}

export interface UserItem {
  id: number
  username: string
  display_name: string
  email: string
  source: string
  role: string
  status: string
  must_change_password: boolean
  last_login_at?: string
  created_at: string
}

export async function login(username: string, password: string): Promise<LoginResult> {
  return unwrap(await client.post('/auth/login', { username, password }))
}

export async function logout(): Promise<void> {
  await client.post('/auth/logout')
}

export async function me(apiKey?: string): Promise<AuthUser> {
  const headers = apiKey ? { 'X-API-Key': apiKey } : undefined
  return unwrap(await client.get('/auth/me', { headers }))
}

export async function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  await client.post('/auth/password', { current_password: currentPassword, new_password: newPassword })
}

export async function listSessions(): Promise<{ list: SessionItem[] }> {
  return unwrap(await client.get('/auth/sessions'))
}

export async function revokeSession(id: number): Promise<void> {
  await client.post(`/auth/sessions/${id}/revoke`)
}

export async function listKeys(): Promise<{ list: APIKeyItem[] }> {
  return unwrap(await client.get('/auth/keys'))
}

export async function createKey(payload: {
  name: string
  role?: string
  expires_at?: string
}): Promise<{ key: APIKeyItem; plaintext: string }> {
  return unwrap(await client.post('/auth/keys', payload))
}

export async function revokeKey(id: number): Promise<void> {
  await client.post(`/auth/keys/${id}/revoke`)
}

// ===== 管理员 =====

export async function listUsers(params: {
  offset?: number
  limit?: number
  search?: string
  status?: string
}): Promise<{ list: UserItem[]; total: number }> {
  return unwrap(await client.get('/users', { params }))
}

export async function createUser(payload: {
  username: string
  display_name?: string
  email?: string
  password: string
  role?: string
  must_change_password?: boolean
}): Promise<UserItem> {
  return unwrap(await client.post('/users', payload))
}

export async function updateUser(id: number, payload: { display_name?: string; email?: string }): Promise<UserItem> {
  return unwrap(await client.patch(`/users/${id}`, payload))
}

export async function setUserRole(id: number, role: string): Promise<void> {
  await client.post(`/users/${id}/role`, { role })
}

export async function setUserStatus(id: number, status: string): Promise<void> {
  await client.post(`/users/${id}/status`, { status })
}

export async function resetUserPassword(id: number, password?: string): Promise<{ password: string }> {
  return unwrap(await client.post(`/users/${id}/password/reset`, { password: password ?? '' }))
}

export async function listUserSessions(id: number): Promise<{ list: SessionItem[] }> {
  return unwrap(await client.get(`/users/${id}/sessions`))
}

export async function revokeUserSessions(id: number): Promise<void> {
  await client.post(`/users/${id}/sessions/revoke-all`)
}

export async function adminListKeys(userId?: number): Promise<{ list: APIKeyItem[] }> {
  return unwrap(await client.get('/api-keys', { params: userId ? { user_id: userId } : {} }))
}

export async function adminCreateKey(payload: {
  user_id: number
  name: string
  role?: string
  expires_at?: string
}): Promise<{ key: APIKeyItem; plaintext: string }> {
  return unwrap(await client.post('/api-keys', payload))
}

export async function adminRevokeKey(id: number): Promise<void> {
  await client.post(`/api-keys/${id}/revoke`)
}