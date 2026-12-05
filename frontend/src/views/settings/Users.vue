<template>
  <div class="page">
    <a-card title="用户管理" :bordered="false">
      <template #extra>
        <a-button type="primary" @click="openCreate">新建用户</a-button>
      </template>

      <a-space class="filters">
        <a-input v-model:value="search" placeholder="搜索用户名/显示名/邮箱" allow-clear style="width: 260px" @press-enter="reload" />
        <a-select v-model:value="status" :options="statusOptions" allow-clear placeholder="状态" style="width: 130px" />
        <a-button @click="reload">查询</a-button>
      </a-space>

      <a-table
        :columns="columns"
        :data-source="users"
        :loading="loading"
        row-key="id"
        size="middle"
        :pagination="{ current: page, pageSize, total, showSizeChanger: false }"
        @change="onTableChange"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'role'">
            <a-select
              :value="record.role"
              :options="roleOptions"
              size="small"
              style="width: 110px"
              @change="(v: string) => changeRole(record, v)"
            />
          </template>
          <template v-else-if="column.key === 'status'">
            <a-switch
              :checked="record.status === 'active'"
              checked-children="启用"
              un-checked-children="停用"
              @change="(checked: boolean) => changeStatus(record, checked)"
            />
          </template>
          <template v-else-if="column.key === 'lastLogin'">
            {{ record.last_login_at ? formatTime(record.last_login_at) : '从未登录' }}
          </template>
          <template v-else-if="column.key === 'action'">
            <a-space>
              <a-button size="small" @click="openEdit(record)">编辑</a-button>
              <a-button size="small" danger @click="resetPassword(record)">重置密码</a-button>
              <a-button size="small" @click="revokeSessions(record)">踢下线</a-button>
            </a-space>
          </template>
        </template>
      </a-table>
    </a-card>

    <a-modal v-model:open="createOpen" title="新建用户" :confirm-loading="saving" @ok="submitCreate">
      <a-form layout="vertical">
        <a-form-item label="用户名" required>
          <a-input v-model:value="form.username" placeholder="小写字母/数字/._-，3-64 位" />
        </a-form-item>
        <a-form-item label="显示名">
          <a-input v-model:value="form.display_name" />
        </a-form-item>
        <a-form-item label="邮箱">
          <a-input v-model:value="form.email" />
        </a-form-item>
        <a-form-item label="初始密码" required>
          <a-input-password v-model:value="form.password" placeholder="至少 12 个字符" />
        </a-form-item>
        <a-form-item label="角色">
          <a-select v-model:value="form.role" :options="roleOptions" />
        </a-form-item>
        <a-form-item>
          <a-checkbox v-model:checked="form.must_change_password">首次登录强制修改密码</a-checkbox>
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="editOpen" title="编辑用户" :confirm-loading="saving" @ok="submitEdit">
      <a-form layout="vertical">
        <a-form-item label="用户名">
          <a-input :value="editing?.username" disabled />
        </a-form-item>
        <a-form-item label="显示名">
          <a-input v-model:value="editForm.display_name" />
        </a-form-item>
        <a-form-item label="邮箱">
          <a-input v-model:value="editForm.email" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="secretOpen" title="临时密码" :footer="null">
      <a-alert type="warning" show-icon message="密码只显示这一次，请转交用户并提示其登录后立即修改。" />
      <a-typography-paragraph copyable class="plaintext">{{ secret }}</a-typography-paragraph>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message, Modal } from 'ant-design-vue'
import * as authApi from '@/api/auth'
import type { UserItem } from '@/api/auth'

const columns = [
  { title: '用户名', dataIndex: 'username', key: 'username' },
  { title: '显示名', dataIndex: 'display_name', key: 'display_name' },
  { title: '邮箱', dataIndex: 'email', key: 'email', ellipsis: true },
  { title: '来源', dataIndex: 'source', key: 'source', width: 100 },
  { title: '角色', key: 'role', width: 130 },
  { title: '状态', key: 'status', width: 110 },
  { title: '最后登录', key: 'lastLogin', width: 180 },
  { title: '操作', key: 'action', width: 260 },
]
const roleOptions = [
  { label: '只读', value: 'readonly' },
  { label: '操作员', value: 'operator' },
  { label: '管理员', value: 'admin' },
]
const statusOptions = [
  { label: '启用', value: 'active' },
  { label: '停用', value: 'disabled' },
]

const users = ref<UserItem[]>([])
const loading = ref(false)
const saving = ref(false)
const search = ref('')
const status = ref<string | undefined>()
const page = ref(1)
const pageSize = ref(50)
const total = ref(0)

const createOpen = ref(false)
const editOpen = ref(false)
const secretOpen = ref(false)
const secret = ref('')
const editing = ref<UserItem | null>(null)

const form = reactive({
  username: '',
  display_name: '',
  email: '',
  password: '',
  role: 'readonly',
  must_change_password: true,
})
const editForm = reactive({ display_name: '', email: '' })

function formatTime(v: string) {
  return new Date(v).toLocaleString()
}

async function reload() {
  loading.value = true
  try {
    const res = await authApi.listUsers({
      offset: (page.value - 1) * pageSize.value,
      limit: pageSize.value,
      search: search.value.trim(),
      status: status.value,
    })
    users.value = res.list
    total.value = res.total
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}

function onTableChange(pagination: { current?: number }) {
  page.value = pagination.current || 1
  reload()
}

function openCreate() {
  form.username = ''
  form.display_name = ''
  form.email = ''
  form.password = ''
  form.role = 'readonly'
  form.must_change_password = true
  createOpen.value = true
}

async function submitCreate() {
  if (!form.username || !form.password) {
    message.warning('用户名和初始密码必填')
    return
  }
  saving.value = true
  try {
    await authApi.createUser({ ...form, username: form.username.trim() })
    message.success('用户已创建')
    createOpen.value = false
    await reload()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '创建失败')
  } finally {
    saving.value = false
  }
}

function openEdit(record: UserItem) {
  editing.value = record
  editForm.display_name = record.display_name
  editForm.email = record.email
  editOpen.value = true
}

async function submitEdit() {
  if (!editing.value) return
  saving.value = true
  try {
    await authApi.updateUser(editing.value.id, { ...editForm })
    message.success('已更新')
    editOpen.value = false
    await reload()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '更新失败')
  } finally {
    saving.value = false
  }
}

async function changeRole(record: UserItem, role: string) {
  try {
    await authApi.setUserRole(record.id, role)
    message.success('角色已更新')
    await reload()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '修改失败')
    await reload()
  }
}

function changeStatus(record: UserItem, checked: boolean) {
  Modal.confirm({
    title: checked ? `启用用户 ${record.username}？` : `停用用户 ${record.username}？`,
    content: checked ? '' : '停用会立即吊销该用户的全部会话与 API Key。',
    okText: checked ? '启用' : '停用',
    okButtonProps: { danger: !checked },
    async onOk() {
      try {
        await authApi.setUserStatus(record.id, checked ? 'active' : 'disabled')
        message.success('状态已更新')
      } catch (e) {
        message.error(e instanceof Error ? e.message : '修改失败')
      } finally {
        await reload()
      }
    },
  })
}

function resetPassword(record: UserItem) {
  Modal.confirm({
    title: `重置 ${record.username} 的密码？`,
    content: '将生成一次性临时密码，并强制该用户下次登录修改；同时吊销其全部会话与 API Key。',
    okText: '重置',
    okButtonProps: { danger: true },
    async onOk() {
      try {
        const res = await authApi.resetUserPassword(record.id)
        secret.value = res.password
        secretOpen.value = true
      } catch (e) {
        message.error(e instanceof Error ? e.message : '重置失败')
      }
    },
  })
}

function revokeSessions(record: UserItem) {
  Modal.confirm({
    title: `让 ${record.username} 全部下线？`,
    async onOk() {
      try {
        await authApi.revokeUserSessions(record.id)
        message.success('已吊销全部会话')
      } catch (e) {
        message.error(e instanceof Error ? e.message : '操作失败')
      }
    },
  })
}

onMounted(reload)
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