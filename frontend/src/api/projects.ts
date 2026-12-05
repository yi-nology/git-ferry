import http from './http'

/** 项目（E2 资源边界）。 */
export interface Project {
  id: number
  key: string
  name: string
  description: string
  status: 'active' | 'archived'
  created_by: number
  created_at: string
  updated_at: string
}

/** 用户组（授权主体）。 */
export interface Group {
  id: number
  key: string
  name: string
  description: string
  created_by: number
  created_at: string
  updated_at: string
}

/** 项目授权绑定。 */
export interface Grant {
  id: number
  subject_type: 'user' | 'group'
  subject_id: number
  project_id: number
  role: 'admin' | 'operator' | 'readonly'
  created_by: number
  created_at: string
}

export interface GroupMemberUser {
  id: number
  username: string
  display_name: string
  email?: string
  role?: string
  status?: string
}

/** 可授权用户目录（任意已认证用户可见的最小字段）。 */
export interface DirectoryUser {
  id: number
  username: string
  display_name: string
}

export const directoryApi = {
  users: (search?: string) =>
    http.get<unknown, { list: DirectoryUser[]; total: number }>('/directory/users', { params: { search } }),
}

export const projectApi = {
  list: () => http.get<unknown, { list: Project[] }>('/projects'),
  create: (data: { key: string; name?: string; description?: string }) =>
    http.post<unknown, Project>('/projects', data),
  update: (id: number, data: { name?: string; description?: string; status?: string }) =>
    http.post<unknown, Project>(`/projects/${id}/update`, data),
  grants: (id: number) => http.get<unknown, { list: Grant[] }>(`/projects/${id}/grants`),
  setGrant: (id: number, data: { subject_type: string; subject_id: number; role: string }) =>
    http.post<unknown, Grant>(`/projects/${id}/grants`, data),
  deleteGrant: (id: number, grantId: number) =>
    http.post<unknown, null>(`/projects/${id}/grants/${grantId}/delete`),
  moveResource: (sourceId: number, data: { resource_type: string; identifier: string; target_project_id: number }) =>
    http.post<unknown, { resource_type: string; identifier: string; source_project_id: number; target_project_id: number }>(
      `/projects/${sourceId}/move`,
      data,
    ),
}

export const groupApi = {
  list: () => http.get<unknown, { list: Group[] }>('/groups'),
  create: (data: { key: string; name?: string; description?: string }) =>
    http.post<unknown, Group>('/groups', data),
  update: (id: number, data: { name?: string; description?: string }) =>
    http.post<unknown, Group>(`/groups/${id}/update`, data),
  remove: (id: number) => http.post<unknown, null>(`/groups/${id}/delete`),
  members: (id: number) => http.get<unknown, { list: GroupMemberUser[] }>(`/groups/${id}/members`),
  addMember: (id: number, userId: number) =>
    http.post<unknown, null>(`/groups/${id}/members`, { user_id: userId }),
  removeMember: (id: number, userId: number) =>
    http.post<unknown, null>(`/groups/${id}/members/delete`, { user_id: userId }),
}