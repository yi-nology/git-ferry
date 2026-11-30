<template>
  <div>
    <a-space class="toolbar" wrap>
      <a-button type="primary" @click="showCreate = true">创建分发组</a-button>
      <a-button :loading="loading" @click="loadGroups">刷新</a-button>
    </a-space>

    <a-alert
      v-if="created"
      type="success"
      show-icon
      closable
      style="margin: 12px 0"
      :message="`分发组已创建:${created.group?.name},成员任务 ${created.members?.length ?? 0} 个已一次建齐(可在同步任务页独立触发)`"
      @close="created = null"
    />

    <a-table
      :data-source="groups"
      :columns="groupColumns"
      row-key="name"
      size="middle"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'source'">
          <code>{{ record.group?.source_repo_key }}</code>
          <span class="muted"> ({{ record.group?.source_branch }} → {{ record.group?.target_branch }})</span>
        </template>
        <template v-else-if="column.key === 'health'">
          <a-tag :color="healthColor(record)">{{ record.healthy }}/{{ record.members }}</a-tag>
        </template>
        <template v-else-if="column.key === 'topology'">
          <span class="topo">
            <code>{{ record.group?.source_repo_key }}</code>
            <span v-for="k in record.member_keys" :key="k" class="topo-edge">→ {{ k }}</span>
          </span>
        </template>
        <template v-else-if="column.key === 'op'">
          <a-space>
            <a-button size="small" @click="openStatus(record.group?.name)">状态</a-button>
            <a-button size="small" @click="openAddTarget(record.group?.name)">加目标</a-button>
            <a-popconfirm title="删除组(成员任务解绑保留)?" @confirm="removeGroup(record.group?.name)">
              <a-button size="small" danger>删除</a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- 组状态抽屉:成员任务表即拓扑视图(源 → 成员,逐成员状态) -->
    <a-drawer v-model:open="statusOpen" :title="`分发组拓扑 · ${statusName}`" width="720">
      <a-descriptions v-if="status" size="small" :column="3" style="margin-bottom: 12px">
        <a-descriptions-item label="源">{{ status.group?.source_repo_key }}</a-descriptions-item>
        <a-descriptions-item label="健康">{{ status.healthy }}/{{ status.members?.length }}</a-descriptions-item>
        <a-descriptions-item label="成功率">{{ status.success_rate?.toFixed(0) }}%</a-descriptions-item>
      </a-descriptions>
      <a-alert
        v-if="status?.degraded || status?.disabled"
        :type="status?.degraded ? 'warning' : 'info'"
        show-icon
        style="margin-bottom: 12px"
        :message="`降级 ${status?.degraded ?? 0} · 停用 ${status?.disabled ?? 0} · 未跑 ${status?.unrun ?? 0}`"
      />
      <div class="topo-view">
        <div class="topo-source">
          <a-tag color="blue">Source of Truth</a-tag>
          <code>{{ status?.group?.source_repo_key }}</code>
        </div>
        <a-table
          :data-source="status?.members || []"
          :columns="memberColumns"
          row-key="task_key"
          size="middle"
          :pagination="false"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'platform'">{{ record.target_platform || '—' }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="memberColor(record.last_status)">{{ record.last_status || '未执行' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'drift'">
              <a-tag v-if="record.drift_status" :color="record.drift_status === 'in_sync' ? 'green' : 'orange'">
                {{ record.drift_status }}
              </a-tag>
              <span v-else class="muted">未对账</span>
            </template>
            <template v-else-if="column.key === 'run'">
              {{ record.last_run_at?.replace('T', ' ').slice(0, 19) || '—' }}
            </template>
          </template>
        </a-table>
      </div>
    </a-drawer>

    <!-- 创建组 -->
    <a-modal v-model:open="showCreate" title="创建分发组(一源多目标)" @ok="createGroup" :confirm-loading="creating">
      <a-form layout="vertical">
        <a-form-item label="组名" required>
          <a-input v-model:value="form.name" placeholder="如 oss-mirror" />
        </a-form-item>
        <a-form-item label="源仓(Source of Truth)" required>
          <a-input v-model:value="form.source_repo_key" placeholder="已导入的源仓 key" />
        </a-form-item>
        <a-space>
          <a-form-item label="源分支"><a-input v-model:value="form.source_branch" placeholder="main" /></a-form-item>
          <a-form-item label="目标分支"><a-input v-model:value="form.target_branch" placeholder="main" /></a-form-item>
          <a-form-item label="组级 cron"><a-input v-model:value="form.cron" placeholder="0 2 * * *(可空)" /></a-form-item>
        </a-space>
        <a-form-item label="目标仓(每行一个已导入仓 key)" required>
          <a-textarea v-model:value="targetsText" :rows="4" placeholder="tgt-repo-a&#10;tgt-repo-b&#10;tgt-repo-c" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 加目标 -->
    <a-modal v-model:open="addOpen" title="追加目标(增量扩拓扑)" @ok="addTarget" :confirm-loading="adding">
      <a-form layout="vertical">
        <a-form-item label="目标仓 key" required>
          <a-input v-model:value="addRepoKey" placeholder="已导入的目标仓 key" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  opsApi,
  type DistributionGroupCreateResult,
  type DistributionGroupStatus,
  type DistributionGroupSummary,
} from '@/api/ops'
import { notifyError, notifySuccess } from '@/utils/notify'

defineOptions({ name: 'DistributionPanel' })

const loading = ref(false)
const creating = ref(false)
const adding = ref(false)
const groups = ref<DistributionGroupSummary[]>([])
const created = ref<DistributionGroupCreateResult | null>(null)

const statusOpen = ref(false)
const statusName = ref('')
const status = ref<DistributionGroupStatus | null>(null)

const showCreate = ref(false)
const form = ref({ name: '', source_repo_key: '', source_branch: '', target_branch: '', cron: '' })
const targetsText = ref('')

const addOpen = ref(false)
const addName = ref('')
const addRepoKey = ref('')

const groupColumns = [
  { title: '组', dataIndex: ['group', 'name'] },
  { title: '源(Source of Truth)', key: 'source' },
  { title: '健康', key: 'health', width: 100 },
  { title: '拓扑', key: 'topology', ellipsis: true },
  { title: '', key: 'op', width: 220 },
]
const memberColumns = [
  { title: '目标仓', dataIndex: 'target_repo_key', ellipsis: true },
  { title: '平台', key: 'platform', width: 110 },
  { title: '最近状态', key: 'status', width: 100 },
  { title: '对账', key: 'drift', width: 100 },
  { title: '最近运行', key: 'run', width: 170 },
]

function healthColor(record: DistributionGroupSummary) {
  const p = record.members > 0 ? (record.healthy * 100) / record.members : 0
  return p >= 100 ? 'green' : p >= 50 ? 'orange' : 'red'
}
function memberColor(status?: string) {
  switch (status) {
    case 'success':
      return 'green'
    case 'failed':
      return 'red'
    case 'partial':
    case 'unknown':
      return 'orange'
    case '':
    case undefined:
      return 'default'
    default:
      return 'blue'
  }
}

async function loadGroups() {
  loading.value = true
  try {
    groups.value = (await opsApi.listDistributionGroups()) || []
  } catch (e) {
    notifyError(e, '加载分发组失败')
  } finally {
    loading.value = false
  }
}

async function openStatus(name?: string) {
  if (!name) return
  statusName.value = name
  try {
    status.value = await opsApi.distributionGroupStatus(name)
    statusOpen.value = true
  } catch (e) {
    notifyError(e, '加载组状态失败')
  }
}

function openAddTarget(name?: string) {
  if (!name) return
  addName.value = name
  addRepoKey.value = ''
  addOpen.value = true
}

async function createGroup() {
  creating.value = true
  try {
    const targets = targetsText.value
      .split('\n')
      .map((x) => x.trim())
      .filter(Boolean)
      .map((k) => ({ target_repo_key: k, enabled: true }))
    if (!form.value.name || !form.value.source_repo_key || targets.length === 0) {
      notifyError(new Error('missing fields'), '组名/源仓/至少一个目标必填')
      return
    }
    created.value = await opsApi.createDistributionGroup({
      name: form.value.name,
      source_repo_key: form.value.source_repo_key,
      source_branch: form.value.source_branch || 'main',
      target_branch: form.value.target_branch || 'main',
      cron: form.value.cron,
      targets,
    })
    showCreate.value = false
    form.value = { name: '', source_repo_key: '', source_branch: '', target_branch: '', cron: '' }
    targetsText.value = ''
    await loadGroups()
  } catch (e) {
    notifyError(e, '创建分发组失败')
  } finally {
    creating.value = false
  }
}

async function addTarget() {
  adding.value = true
  try {
    await opsApi.addDistributionTarget(addName.value, addRepoKey.value, true)
    notifySuccess('目标已追加,成员任务已创建')
    addOpen.value = false
    if (statusOpen.value) await openStatus(addName.value)
    await loadGroups()
  } catch (e) {
    notifyError(e, '追加目标失败')
  } finally {
    adding.value = false
  }
}

async function removeGroup(name?: string) {
  if (!name) return
  try {
    const res = await opsApi.deleteDistributionGroup(name)
    notifySuccess(`组已删除,${res.unbound} 个成员任务解绑保留`)
    await loadGroups()
  } catch (e) {
    notifyError(e, '删除分发组失败')
  }
}

onMounted(loadGroups)
</script>

<style scoped>
.toolbar {
  margin-bottom: 8px;
}
.muted {
  font-size: 12px;
  color: rgba(0, 0, 0, 0.45);
}
.topo {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  align-items: center;
}
.topo-edge {
  font-size: 12px;
  color: rgba(0, 0, 0, 0.65);
  background: rgba(0, 0, 0, 0.04);
  border-radius: 4px;
  padding: 1px 6px;
}
.topo-source {
  margin-bottom: 10px;
  display: flex;
  gap: 8px;
  align-items: center;
}
</style>
