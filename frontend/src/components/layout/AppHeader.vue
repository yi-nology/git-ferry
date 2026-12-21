<template>
  <a-layout-header class="app-header">
    <div class="header-left">
      <a-button type="text" class="collapse-btn" @click="$emit('toggle')">
        <MenuUnfoldOutlined v-if="collapsed" />
        <MenuFoldOutlined v-else />
      </a-button>
      <a-breadcrumb class="header-crumb">
        <a-breadcrumb-item>
          <router-link to="/dashboard">GitFerry</router-link>
        </a-breadcrumb-item>
        <a-breadcrumb-item v-if="parentTitle && parentTitle !== currentTitle">
          {{ parentTitle }}
        </a-breadcrumb-item>
        <a-breadcrumb-item>{{ currentTitle }}</a-breadcrumb-item>
      </a-breadcrumb>
    </div>

    <div class="header-right">
      <a-select
        v-if="projectStore.loaded && projectStore.projects.length"
        :value="projectStore.currentId"
        size="small"
        class="project-switcher"
        :loading="projectStore.loading"
        @change="onProjectChange"
      >
        <template #prefix><FolderOutlined /></template>
        <a-select-option :value="0">全部项目</a-select-option>
        <a-select-option v-for="p in projectStore.projects" :key="p.id" :value="p.id">
          {{ p.name }}
        </a-select-option>
      </a-select>
      <a-tooltip v-if="showAI" title="AI 运维助手">
        <a-button type="text" class="icon-btn" @click="toggleAssistant">
          <RobotOutlined />
        </a-button>
      </a-tooltip>
      <a-divider type="vertical" class="header-divider" />
      <a-dropdown placement="bottomRight">
        <span class="user-trigger" @click.prevent>
          <a-avatar :size="26" class="user-avatar">
            <template #icon><UserOutlined /></template>
          </a-avatar>
          <span v-if="userLabel" class="user-key">{{ userLabel }}</span>
          <a-tag v-if="roleLabel" :color="roleColor" class="user-role">{{ roleLabel }}</a-tag>
          <DownOutlined class="user-caret" />
        </span>
        <template #overlay>
          <a-menu>
            <a-menu-item key="password" @click="go('/settings/password')">
              <LockOutlined />
              <span>修改密码</span>
            </a-menu-item>
            <a-menu-item key="sessions" @click="go('/settings/sessions')">
              <ClockCircleOutlined />
              <span>我的会话</span>
            </a-menu-item>
            <a-menu-item key="keys" @click="go('/settings/api-keys')">
              <KeyOutlined />
              <span>我的 API Key</span>
            </a-menu-item>
            <a-menu-item v-if="authStore.isAdmin" key="users" @click="go('/settings/users')">
              <TeamOutlined />
              <span>用户管理</span>
            </a-menu-item>
            <a-menu-divider />
            <a-menu-item key="logout" @click="handleLogout">
              <LogoutOutlined />
              <span>退出登录</span>
            </a-menu-item>
          </a-menu>
        </template>
      </a-dropdown>
    </div>
  </a-layout-header>
</template>

<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  UserOutlined,
  DownOutlined,
  LogoutOutlined,
  RobotOutlined,
  LockOutlined,
  ClockCircleOutlined,
  KeyOutlined,
  TeamOutlined,
  FolderOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { useProjectStore } from '@/stores/project'
import { useAIChat } from '@/composables/useAIChat'

defineProps<{ collapsed: boolean }>()
defineEmits<{ (e: 'toggle'): void }>()

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const projectStore = useProjectStore()
const ai = useAIChat()
// 探测一次 AI 可用性,未启用则顶栏不展示入口
onMounted(() => {
  if (ai.enabled.value === null) void ai.loadStatus()
  if (!projectStore.loaded) void projectStore.fetchProjects()
})

function onProjectChange(value: number) {
  projectStore.select(value)
}

// 仅在 AI 启用时露出入口(false / 探测中均隐藏)
const showAI = computed(() => ai.enabled.value === true)

const currentTitle = computed(() => (route.meta.title as string) || 'GitFerry')

// 面包屑父级：与侧栏分组对齐
const parentTitle = computed(() => {
  const p = route.path
  if (p.startsWith('/sync')) return '同步任务'
  if (p.startsWith('/repos') || p.startsWith('/local-repos/')) return '仓库管理'
  if (p.startsWith('/mirror')) return '镜像中心'
  if (p.startsWith('/migration')) return '仓库搬迁'
  if (p.startsWith('/webhook')) return 'Webhook 规则'
  if (p.startsWith('/logs/webhook-events')) return 'Webhook 事件'
  if (p.startsWith('/logs')) return '日志'
  if (p.startsWith('/settings/ai')) return 'AI 助手'
  if (p.startsWith('/settings')) return '系统'
  return ''
})

const userLabel = computed(() => {
  const u = authStore.user
  if (!u) return ''
  return u.display_name || u.username
})

const roleLabel = computed(() => {
  switch (authStore.user?.role) {
    case 'admin':
      return '管理员'
    case 'operator':
      return '操作员'
    case 'readonly':
      return '只读'
    default:
      return ''
  }
})

const roleColor = computed(() => {
  switch (authStore.user?.role) {
    case 'admin':
      return 'blue'
    case 'operator':
      return 'green'
    default:
      return 'default'
  }
})

function go(path: string) {
  router.push(path)
}

function toggleAssistant() {
  ai.toggle()
}

async function handleLogout() {
  // AI 会话含业务上下文,换账号登录不应延续上一账号的对话
  ai.reset()
  await authStore.logout()
  router.push('/login')
}
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.app-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: $header-height;
  padding: 0 16px 0 8px;
  background: $bg-primary;
  border-bottom: 1px solid $border-muted;
  z-index: 10;
}

.header-left {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.collapse-btn {
  font-size: 16px;
  width: 32px;
  height: 32px;
  color: $text-secondary;

  &:hover {
    color: $text-primary;
    background: $bg-hover;
  }
}

.header-crumb {
  :deep(.ant-breadcrumb-link) {
    font-size: $fs-body;
  }
}

.header-right {
  display: flex;
  align-items: center;
  gap: 4px;
}

.project-switcher {
  min-width: 150px;
  margin-right: 8px;
}

.icon-btn {
  width: 32px;
  height: 32px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: $text-secondary;
  border-radius: $radius-md;

  &:hover {
    color: $primary;
    background: $primary-soft;
  }
}

.header-divider {
  height: 16px;
  margin: 0 8px;
}

.user-trigger {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 4px 8px;
  border-radius: $radius-md;
  cursor: pointer;
  transition: background $duration-fast $ease;

  &:hover {
    background: $bg-hover;
  }
}

.user-avatar {
  background: $primary;
  flex-shrink: 0;
}

.user-key {
  font-size: 12px;
  color: $text-secondary;
  max-width: 140px;
}

.user-role {
  margin: 0;
  font-size: 11px;
  line-height: 18px;
  padding: 0 6px;
}

.user-caret {
  font-size: 10px;
  color: $text-tertiary;
}
</style>
