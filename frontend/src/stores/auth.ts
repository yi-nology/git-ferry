import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { useLocalStorage } from '@vueuse/core'
import * as authApi from '@/api/auth'
import type { AuthUser } from '@/api/auth'

export const useAuthStore = defineStore('auth', () => {
  // API Key 兼容模式：仍存 localStorage（CLI/临时使用）；账号登录只依赖 HttpOnly Cookie。
  const apiKey = useLocalStorage<string>('git-sync-api-key', '')
  const user = ref<AuthUser | null>(null)
  const mode = ref<'session' | 'apikey'>(apiKey.value ? 'apikey' : 'session')
  const ready = ref(false)

  const isAuthenticated = computed(() => !!user.value)
  const isAdmin = computed(() => user.value?.role === 'admin')
  const canWrite = computed(() => user.value?.role === 'admin' || user.value?.role === 'operator')
  const mustChangePassword = computed(() => !!user.value?.must_change_password)

  /** 当前用户在指定项目的角色（未直接/经组授权则为空）。 */
  function projectRole(projectId: number): 'admin' | 'operator' | 'readonly' | undefined {
    if (!projectId) return undefined
    return user.value?.projects?.[String(projectId)]
  }

  /** 项目级写权限：全局 admin/operator 或项目 admin/operator。 */
  function canWriteProject(projectId: number): boolean {
    if (canWrite.value) return true
    const r = projectRole(projectId)
    return r === 'admin' || r === 'operator'
  }

  /** 项目治理权限：全局 admin 或项目 admin。 */
  function canManageProject(projectId: number): boolean {
    if (isAdmin.value) return true
    return projectRole(projectId) === 'admin'
  }

  async function fetchMe() {
    try {
      const me = await authApi.me(mode.value === 'apikey' ? apiKey.value : undefined)
      user.value = me
      mode.value = me.source === 'api_key' || me.source === 'env_key' ? 'apikey' : 'session'
    } catch {
      user.value = null
      if (mode.value === 'apikey' && !apiKey.value) mode.value = 'session'
    } finally {
      ready.value = true
    }
  }

  async function login(username: string, password: string) {
    const me = await authApi.login(username, password)
    apiKey.value = ''
    user.value = me
    mode.value = 'session'
    ready.value = true
  }

  async function loginWithKey(key: string) {
    apiKey.value = key
    mode.value = 'apikey'
    await fetchMe()
    if (!user.value) {
      apiKey.value = ''
      throw new Error('API Key 无效或已过期')
    }
  }

  async function logout() {
    try {
      if (mode.value === 'session') await authApi.logout()
    } catch {
      // 本地状态仍要清
    }
    user.value = null
    if (mode.value === 'apikey') apiKey.value = ''
  }

  function handleUnauthorized() {
    user.value = null
    if (mode.value === 'apikey') apiKey.value = ''
  }

  // 兼容旧组件：只设置 Key，不立即校验；Login 页会调 loginWithKey。
  function setApiKey(key: string) {
    apiKey.value = key
    mode.value = 'apikey'
  }

  function clearApiKey() {
    apiKey.value = ''
    if (mode.value === 'apikey') user.value = null
  }

  function getApiKey() {
    return apiKey.value
  }

  return {
    apiKey,
    user,
    mode,
    ready,
    isAuthenticated,
    isAdmin,
    canWrite,
    mustChangePassword,
    projectRole,
    canWriteProject,
    canManageProject,
    fetchMe,
    login,
    loginWithKey,
    logout,
    handleUnauthorized,
    setApiKey,
    clearApiKey,
    getApiKey,
  }
})