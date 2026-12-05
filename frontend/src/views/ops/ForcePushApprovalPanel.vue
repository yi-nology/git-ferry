<template>
  <div class="fp-approval-panel">
    <a-card size="small" class="fp-card">
      <template #title>
        <span>强推审批</span>
        <a-typography-text type="secondary" class="card-hint">
          block 策略触发后的覆盖授权；一次性、绑定目标 HEAD、申请人不能自批
        </a-typography-text>
      </template>

      <a-space wrap class="fp-toolbar">
        <a-button type="primary" :loading="loading" @click="load">刷新</a-button>
        <a-tag color="orange">待审批 {{ pendingCount }}</a-tag>
        <a-select v-model:value="statusFilter" style="width: 130px">
          <a-select-option value="all">全部</a-select-option>
          <a-select-option value="pending">待审批</a-select-option>
          <a-select-option value="approved">已放行</a-select-option>
          <a-select-option value="consumed">已用掉</a-select-option>
          <a-select-option value="revoked">已撤销</a-select-option>
        </a-select>
      </a-space>

      <a-collapse v-if="auth.canWrite" ghost class="fp-request">
        <a-collapse-panel key="request" header="手工发起审批">
          <a-form layout="vertical" @submit.prevent="submitRequest">
            <a-row :gutter="12">
              <a-col :xs="24" :md="8">
                <a-form-item label="任务 key" required>
                  <a-input v-model:value="form.task_key" placeholder="owner/repo" />
                </a-form-item>
              </a-col>
              <a-col :xs="24" :md="6">
                <a-form-item label="分支" required>
                  <a-input v-model:value="form.branch" placeholder="main" />
                </a-form-item>
              </a-col>
              <a-col :xs="24" :md="10">
                <a-form-item label="目标 HEAD（可选，绑定放行状态）">
                  <a-input v-model:value="form.target_ref" placeholder="目标分支当前 SHA" />
                </a-form-item>
              </a-col>
              <a-col :span="24">
                <a-form-item label="申请理由">
                  <a-input v-model:value="form.reason" placeholder="为什么需要覆盖目标分支" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-button type="primary" html-type="submit" :loading="submitting">提交申请</a-button>
          </a-form>
        </a-collapse-panel>
      </a-collapse>

      <a-table
        :data-source="filtered"
        :columns="columns"
        :loading="loading"
        row-key="id"
        size="small"
        :pagination="{ pageSize: 10, showSizeChanger: true }"
        :scroll="{ x: 1080 }"
        class="fp-table"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'status'">
            <a-tag :color="statusColor(record)">{{ statusText(record) }}</a-tag>
          </template>
          <template v-else-if="column.key === 'requested_by'">
            <span class="mono">{{ record.requested_by || '—' }}</span>
          </template>
          <template v-else-if="column.key === 'approved_by'">
            <span class="mono">{{ record.approved_by || '—' }}</span>
          </template>
          <template v-else-if="column.key === 'target_ref'">
            <span class="mono dim">{{ shortSha(record.target_ref) || '未绑定' }}</span>
          </template>
          <template v-else-if="column.key === 'created_at'">
            <span class="dim">{{ formatTime(record.created_at) }}</span>
          </template>
          <template v-else-if="column.key === 'action'">
            <a-space :size="4">
              <a-tooltip v-if="statusOf(record) === 'pending' && auth.isAdmin" :title="selfApprovalTip(record)">
                <a-popconfirm
                  title="批准这次强推？放行一次性且绑定当前目标 HEAD"
                  ok-text="批准"
                  cancel-text="取消"
                  :disabled="isSelf(record)"
                  @confirm="approve(record)"
                >
                  <a-button size="small" type="primary" :disabled="isSelf(record)">批准</a-button>
                </a-popconfirm>
              </a-tooltip>
              <a-popconfirm
                v-if="auth.isAdmin && ['pending', 'approved'].includes(statusOf(record))"
                title="撤销这条放行？撤销后需要重新审批"
                ok-text="撤销"
                cancel-text="取消"
                @confirm="revoke(record)"
              >
                <a-button size="small" danger>撤销</a-button>
              </a-popconfirm>
              <span v-if="!auth.isAdmin || !['pending', 'approved'].includes(statusOf(record))" class="dim">—</span>
            </a-space>
          </template>
        </template>
      </a-table>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { opsApi, type ForcePushApproval } from '@/api/ops'
import { useAuthStore } from '@/stores/auth'
import { formatTime } from '@/utils'

defineOptions({ name: 'ForcePushApprovalPanel' })

type ApprovalStatus = 'pending' | 'approved' | 'consumed' | 'revoked'

const auth = useAuthStore()
const loading = ref(false)
const submitting = ref(false)
const statusFilter = ref<'all' | ApprovalStatus>('all')
const items = ref<ForcePushApproval[]>([])
const form = reactive({ task_key: '', branch: '', reason: '', target_ref: '' })

const columns = [
  { title: '任务', dataIndex: 'task_key', key: 'task_key', width: 180 },
  { title: '分支', dataIndex: 'branch', key: 'branch', width: 130 },
  { title: '状态', key: 'status', width: 100 },
  { title: '申请人', key: 'requested_by', width: 180 },
  { title: '批准人', key: 'approved_by', width: 180 },
  { title: '目标 HEAD', key: 'target_ref', width: 130 },
  { title: '创建时间', key: 'created_at', width: 170 },
  { title: '操作', key: 'action', width: 140, fixed: 'right' },
]

const pendingCount = computed(() => items.value.filter((i) => statusOf(i) === 'pending').length)
const filtered = computed(() =>
  statusFilter.value === 'all' ? items.value : items.value.filter((i) => statusOf(i) === statusFilter.value),
)
const currentActor = computed(() => {
  const u = auth.user
  if (!u) return ''
  return u.display_name && u.username ? `${u.display_name}@${u.username}` : u.username
})

function statusOf(r: ForcePushApproval): ApprovalStatus {
  if (r.revoked_at) return 'revoked'
  if (r.consumed_at) return 'consumed'
  if (r.approved) return 'approved'
  return 'pending'
}

function statusText(r: ForcePushApproval): string {
  return { pending: '待审批', approved: '已放行', consumed: '已用掉', revoked: '已撤销' }[statusOf(r)]
}

function statusColor(r: ForcePushApproval): string {
  return { pending: 'orange', approved: 'green', consumed: 'blue', revoked: 'default' }[statusOf(r)]
}

function shortSha(sha?: string): string {
  return sha ? sha.slice(0, 10) : ''
}

function isSelf(r: ForcePushApproval): boolean {
  return !!r.requested_by && !!currentActor.value && r.requested_by === currentActor.value
}

function selfApprovalTip(r: ForcePushApproval): string {
  return isSelf(r) ? '职责分离：申请人不能批准自己的强推申请' : '批准后一次性放行，绑定目标 HEAD'
}

async function load() {
  loading.value = true
  try {
    const res = await opsApi.forcePushApprovals()
    items.value = res.items ?? []
  } catch (e) {
    message.error((e as Error).message || '审批列表加载失败')
  } finally {
    loading.value = false
  }
}

async function submitRequest() {
  if (!form.task_key.trim() || !form.branch.trim()) {
    message.warning('任务 key 与分支必填')
    return
  }
  submitting.value = true
  try {
    await opsApi.requestForcePush({
      task_key: form.task_key.trim(),
      branch: form.branch.trim(),
      reason: form.reason.trim() || undefined,
      target_ref: form.target_ref.trim() || undefined,
    })
    message.success('审批申请已提交')
    form.task_key = ''
    form.branch = ''
    form.reason = ''
    form.target_ref = ''
    await load()
  } catch (e) {
    message.error((e as Error).message || '提交失败')
  } finally {
    submitting.value = false
  }
}

async function approve(r: ForcePushApproval) {
  try {
    await opsApi.approveForcePush(r.id)
    message.success(`已批准 ${r.task_key} ${r.branch}`)
    await load()
  } catch (e) {
    message.error((e as Error).message || '批准失败')
  }
}

async function revoke(r: ForcePushApproval) {
  try {
    await opsApi.revokeForcePush(r.id)
    message.success('已撤销')
    await load()
  } catch (e) {
    message.error((e as Error).message || '撤销失败')
  }
}

onMounted(load)
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.fp-toolbar {
  margin-bottom: 12px;
}

.fp-request {
  margin-bottom: 12px;
}

.fp-table {
  margin-top: 4px;
}

.card-hint {
  margin-left: 8px;
  font-size: 12px;
}

.dim {
  color: $text-secondary;
}

.mono {
  font-family: $font-mono;
}
</style>