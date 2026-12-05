<template>
  <div class="page">
    <a-card title="我的 API Key" :bordered="false">
      <template #extra>
        <a-button type="primary" @click="openCreate">新建 Key</a-button>
      </template>
      <a-table :columns="columns" :data-source="keys" :loading="loading" row-key="id" size="middle" :pagination="false">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'status'">
            <a-tag :color="record.revoked_at ? 'red' : 'green'">
              {{ record.revoked_at ? '已吊销' : '有效' }}
            </a-tag>
          </template>
          <template v-else-if="column.key === 'expires'">
            {{ record.expires_at ? formatTime(record.expires_at) : '不过期' }}
          </template>
          <template v-else-if="column.key === 'lastUsed'">
            {{ record.last_used_at ? formatTime(record.last_used_at) : '从未使用' }}
          </template>
          <template v-else-if="column.key === 'action'">
            <a-button v-if="!record.revoked_at" danger size="small" @click="revoke(record.id)">吊销</a-button>
          </template>
        </template>
      </a-table>
    </a-card>

    <a-card v-if="auth.isAdmin.value" title="全部 Key（管理员）" :bordered="false" class="admin-card">
      <a-space class="filters">
        <a-input-number v-model:value="userId" placeholder="用户 ID" style="width: 180px" />
        <a-button @click="loadAdmin">查询</a-button>
      </a-space>
      <a-table :columns="columns" :data-source="adminKeys" :loading="adminLoading" row-key="id" size="middle" :pagination="false">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'status'">
            <a-tag :color="record.revoked_at ? 'red' : 'green'">{{ record.revoked_at ? '已吊销' : '有效' }}</a-tag>
          </template>
          <template v-else-if="column.key === 'expires'">
            {{ record.expires_at ? formatTime(record.expires_at) : '不过期' }}
          </template>
          <template v-else-if="column.key === 'lastUsed'">
            {{ record.last_used_at ? formatTime(record.last_used_at) : '从未使用' }}
          </template>
          <template v-else-if="column.key === 'action'">
            <a-button v-if="!record.revoked_at" danger size="small" @click="adminRevoke(record.id)">吊销</a-button>
          </template>
        </template>
      </a-table>
    </a-card>

    <a-modal v-model:open="createOpen" title="新建 API Key" :confirm-loading="creating" @ok="submitCreate">
      <a-form layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model:value="form.name" placeholder="如：ci-pipeline" />
        </a-form-item>
        <a-form-item label="角色">
          <a-select v-model:value="form.role" :options="roleOptions" allow-clear placeholder="默认继承当前角色" />
        </a-form-item>
        <a-form-item label="有效期（天）">
          <a-input-number v-model:value="form.days" :min="1" :max="3650" style="width: 100%" placeholder="留空表示不过期" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="plainOpen" title="API Key 已创建" :footer="null">
      <a-alert type="warning" show-icon message="明文只显示这一次，请立即复制保存。" />
      <a-typography-paragraph copyable class="plaintext">{{ plaintext }}</a-typography-paragraph>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import * as authApi from '@/api/auth'
import type { APIKeyItem } from '@/api/auth'
import { useAuth } from '@/composables/useAuth'

const auth = useAuth()
const columns = [
  { title: '名称', dataIndex: 'name', key: 'name' },
  { title: '前缀', dataIndex: 'prefix', key: 'prefix' },
  { title: '角色', dataIndex: 'role', key: 'role' },
  { title: '状态', key: 'status' },
  { title: '过期', key: 'expires' },
  { title: '最后使用', key: 'lastUsed' },
  { title: '操作', key: 'action', width: 100 },
]
const roleOptions = [
  { label: '只读', value: 'readonly' },
  { label: '操作员', value: 'operator' },
  { label: '管理员', value: 'admin' },
]

const keys = ref<APIKeyItem[]>([])
const adminKeys = ref<APIKeyItem[]>([])
const loading = ref(false)
const adminLoading = ref(false)
const userId = ref<number | undefined>()
const createOpen = ref(false)
const creating = ref(false)
const plainOpen = ref(false)
const plaintext = ref('')
const form = reactive<{ name: string; role?: string; days?: number }>({ name: '' })

function formatTime(v: string) {
  return new Date(v).toLocaleString()
}

async function load() {
  loading.value = true
  try {
    keys.value = (await authApi.listKeys()).list
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}

async function loadAdmin() {
  adminLoading.value = true
  try {
    adminKeys.value = (await authApi.adminListKeys(userId.value)).list
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载失败')
  } finally {
    adminLoading.value = false
  }
}

function openCreate() {
  form.name = ''
  form.role = undefined
  form.days = undefined
  createOpen.value = true
}

async function submitCreate() {
  if (!form.name.trim()) {
    message.warning('请填写名称')
    return
  }
  creating.value = true
  try {
    const payload: { name: string; role?: string; expires_at?: string } = { name: form.name.trim() }
    if (form.role) payload.role = form.role
    if (form.days) payload.expires_at = new Date(Date.now() + form.days * 86400000).toISOString()
    const res = await authApi.createKey(payload)
    plaintext.value = res.plaintext
    createOpen.value = false
    plainOpen.value = true
    await load()
    if (auth.isAdmin.value) await loadAdmin()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '创建失败')
  } finally {
    creating.value = false
  }
}

async function revoke(id: number) {
  try {
    await authApi.revokeKey(id)
    message.success('已吊销')
    await load()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '吊销失败')
  }
}

async function adminRevoke(id: number) {
  try {
    await authApi.adminRevokeKey(id)
    message.success('已吊销')
    await loadAdmin()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '吊销失败')
  }
}

onMounted(load)
</script>

<style scoped lang="scss">
.page {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.filters {
  margin-bottom: 12px;
}
.plaintext {
  margin-top: 16px;
  padding: 12px;
  background: #f6f6f6;
  border-radius: 6px;
  font-family: monospace;
  word-break: break-all;
}
</style>