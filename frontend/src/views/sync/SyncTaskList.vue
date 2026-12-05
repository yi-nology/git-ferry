<template>
  <div class="page-container">
    <PageHeader title="同步任务" subtitle="管理仓库间的分支同步任务">
      <template #actions>
        <a-button @click="handleRefresh" :loading="taskStore.loading">
          <template #icon><ReloadOutlined /></template>
          刷新
        </a-button>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          创建任务
        </a-button>
      </template>
    </PageHeader>

    <MetricStrip
      :items="[
        { label: '总任务', value: taskStore.total },
        { label: '成功', value: successCount, tone: 'success' },
        { label: '运行中', value: runningCount, tone: 'info' },
        { label: '失败', value: failedCount, tone: failedCount ? 'danger' : 'default' },
        // #56:partial/unknown 单独上卡(>0 才显示),不并进失败
        ...(partialCount ? [{ label: '部分成功', value: partialCount, tone: 'warning' as const }] : []),
        ...(unknownCount ? [{ label: '待对账', value: unknownCount, tone: 'warning' as const }] : []),
      ]"
    />

    <!-- Filter Bar -->
    <div class="filter-bar">
      <a-input
        v-model:value="filters.search"
        placeholder="搜索任务名称..."
        allow-clear
        class="filter-input"
        @pressEnter="handleSearch"
      >
        <template #prefix><SearchOutlined /></template>
      </a-input>
      <a-select
        v-model:value="filters.status"
        placeholder="全部状态"
        allow-clear
        class="filter-select"
        @change="handleSearch"
      >
        <a-select-option value="success">成功</a-select-option>
        <a-select-option value="running">运行中</a-select-option>
        <a-select-option value="failed">失败</a-select-option>
        <a-select-option value="partial">部分成功</a-select-option>
        <a-select-option value="unknown">待对账</a-select-option>
      </a-select>
      <a-select
        v-model:value="filters.repo_key"
        placeholder="全部仓库"
        allow-clear
        show-search
        :filter-option="filterRepoOption"
        class="filter-select"
        @change="handleSearch"
      >
        <a-select-option v-for="repo in repoStore.repos" :key="repo.key" :value="repo.key">
          {{ repo.name }}
        </a-select-option>
      </a-select>
      <a-select
        v-model:value="filters.project_id"
        placeholder="全部项目"
        allow-clear
        class="filter-select"
        @change="handleSearch"
      >
        <a-select-option v-for="p in projectStore.projects" :key="p.id" :value="p.id">
          {{ p.name }}
        </a-select-option>
      </a-select>
    </div>

    <!-- Batch Actions Bar -->
    <div v-if="selectedRowKeys.length > 0" class="batch-bar">
      <div class="batch-info">
        已选择 <strong>{{ selectedRowKeys.length }}</strong> 项
        <a-button type="link" size="small" @click="clearSelection">取消选择</a-button>
      </div>
      <a-popconfirm
        title="确定要删除选中的任务吗？此操作不可恢复。"
        ok-text="确定"
        cancel-text="取消"
        @confirm="handleBatchDelete"
      >
        <a-button danger size="small">
          <template #icon><DeleteOutlined /></template>
          批量删除
        </a-button>
      </a-popconfirm>
    </div>

    <!-- Task Table -->
    <div class="content-card">
      <a-table
        :columns="columns"
        :data-source="taskStore.tasks"
        :loading="taskStore.loading"
        :pagination="paginationConfig"
        :row-selection="{ selectedRowKeys, onChange: onSelectChange }"
        row-key="key"
        @change="handleTableChange"
      >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <span class="task-name">{{ record.name }}</span>
        </template>
        <template v-if="column.key === 'project'">
          <a-tag>{{ projectName(record.project_id) }}</a-tag>
        </template>
        <template v-if="column.key === 'repos'">
          <div class="repo-pair">
            <span class="repo-key">{{ getRepoName(record.source_repo_key) }}</span>
            <ArrowRightOutlined style="color: #BFBFBF; font-size: 12px; margin: 0 4px;" />
            <span class="repo-key">{{ getRepoName(record.target_repo_key) }}</span>
          </div>
        </template>
        <template v-if="column.key === 'branches'">
          <a-space :size="4">
            <span class="branch-tag">{{ record.source_branch }}</span>
            <ArrowRightOutlined style="color: #BFBFBF; font-size: 12px;" />
            <span class="branch-tag">{{ record.target_branch }}</span>
          </a-space>
        </template>
        <template v-if="column.key === 'mode'">
          <a-tag :color="record.sync_mode === 'all' ? 'blue' : 'default'">
            {{ record.sync_mode === 'all' ? '全分支' : '单分支' }}
          </a-tag>
        </template>
        <template v-if="column.key === 'status'">
          <StatusBadge :status="record.last_status" />
        </template>
        <template v-if="column.key === 'last_run'">
          <span class="time-text">{{ record.last_run_at || '未运行' }}</span>
        </template>
        <template v-if="column.key === 'actions'">
          <a-space :size="4">
            <a-tooltip title="立即运行">
              <a-button type="link" size="small" @click="handleRun(record.key)">
                <template #icon><PlayCircleOutlined /></template>
              </a-button>
            </a-tooltip>
            <a-tooltip title="编辑任务">
              <a-button type="link" size="small" @click="openEdit(record)">
                <template #icon><EditOutlined /></template>
              </a-button>
            </a-tooltip>
            <a-popconfirm
              title="确定要删除该任务吗？"
              ok-text="确定"
              cancel-text="取消"
              @confirm="handleDelete(record.key)"
            >
              <a-tooltip title="删除任务">
                <a-button type="link" danger size="small">
                  <template #icon><DeleteOutlined /></template>
                </a-button>
              </a-tooltip>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
      <template #emptyText>
        <a-empty description="暂无同步任务">
          <a-button type="primary" @click="openCreate">
            <template #icon><PlusOutlined /></template>
            创建第一个任务
          </a-button>
        </a-empty>
      </template>
    </a-table>
    </div>

    <!-- Create/Edit Modal -->
    <a-modal
      v-model:open="dialogVisible"
      :title="dialogTitle"
      :width="640"
      @ok="handleSubmit"
      ok-text="确定"
      cancel-text="取消"
    >
      <a-form :model="formData" layout="vertical">
        <a-form-item label="任务名称" required>
          <a-input v-model:value="formData.name" placeholder="请输入任务名称，例如: prod-sync" />
        </a-form-item>

        <a-form-item label="所属项目">
          <a-select
            v-model:value="formData.project_id"
            placeholder="默认项目"
            :disabled="!!editingKey"
            style="width: 100%"
          >
            <a-select-option v-for="p in projectStore.projects" :key="p.id" :value="p.id">
              {{ p.name }}
            </a-select-option>
          </a-select>
          <div v-if="editingKey" class="form-tip">项目归属创建后不可变更</div>
        </a-form-item>

        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="源仓库" required>
              <a-select
                v-model:value="formData.source_repo_key"
                placeholder="选择源仓库"
                show-search
                :filter-option="filterRepoOption"
                style="width: 100%"
              >
                <a-select-option v-for="repo in repoStore.repos" :key="repo.key" :value="repo.key">
                  <span>{{ repo.name }}</span>
                  <span style="color: #8C8C8C; font-size: 12px; margin-left: 8px;">{{ repo.key }}</span>
                </a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="目标仓库" required>
              <a-select
                v-model:value="formData.target_repo_key"
                placeholder="选择目标仓库"
                show-search
                :filter-option="filterRepoOption"
                style="width: 100%"
              >
                <a-select-option v-for="repo in repoStore.repos" :key="repo.key" :value="repo.key">
                  <span>{{ repo.name }}</span>
                  <span style="color: #8C8C8C; font-size: 12px; margin-left: 8px;">{{ repo.key }}</span>
                </a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
        </a-row>

        <a-form-item label="同步模式">
          <a-radio-group v-model:value="formData.sync_mode">
            <a-radio-button value="single">单分支同步</a-radio-button>
            <a-radio-button value="all">全分支同步</a-radio-button>
          </a-radio-group>
        </a-form-item>

        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="源分支">
              <a-input v-model:value="formData.source_branch" placeholder="main" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="目标分支">
              <a-input v-model:value="formData.target_branch" placeholder="main" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-form-item label="定时表达式 (Cron)">
          <a-input v-model:value="formData.cron" placeholder="可选，如 */5 * * * *" />
          <div class="cron-presets">
            <span class="preset-label">常用:</span>
            <a-tag
              v-for="preset in cronPresets"
              :key="preset.value"
              class="cron-preset-tag"
              @click="formData.cron = preset.value"
            >
              {{ preset.label }}
            </a-tag>
          </div>
        </a-form-item>

        <a-form-item label="同步选项">
          <a-space direction="vertical" :size="8" style="width: 100%">
            <a-checkbox v-model:checked="formData.git_tags">
              <span style="font-weight: 500;">同步 Tags</span>
              <span style="color: #8C8C8C; font-size: 12px; margin-left: 8px;">同时推送 git tags 到目标仓库</span>
            </a-checkbox>
            <a-checkbox v-model:checked="formData.git_force">
              <span style="font-weight: 500;">强制推送</span>
              <span style="color: #8C8C8C; font-size: 12px; margin-left: 8px;">使用 --force 推送（谨慎使用）</span>
            </a-checkbox>
            <div style="margin-top: 8px">
              <div style="font-weight: 500; margin-bottom: 4px">强制推送保护</div>
              <a-select
                v-model:value="formData.force_push_policy"
                style="width: 100%"
                :options="forcePushOptions"
              />
              <div style="color: #8C8C8C; font-size: 12px; margin-top: 4px">
                block=拒绝覆盖分歧分支;backup_on_demand=覆盖前自动快照;allow=允许 force
              </div>
              <!-- 策略变更预览:编辑时 diff 原值 → 新值 -->
              <div v-if="policyPreview" class="policy-preview">
                <div class="preview-title">策略变更预览</div>
                <div class="preview-diff">
                  <a-tag :color="policyRisk(previewFrom).color">{{ previewFrom }}</a-tag>
                  <span style="margin: 0 8px">→</span>
                  <a-tag :color="policyRisk(formData.force_push_policy).color">{{ formData.force_push_policy }}</a-tag>
                </div>
                <div class="preview-note">{{ policyRisk(formData.force_push_policy).note }}</div>
                <div v-if="previewRiskUp" class="preview-warn">
                  ⚠ 权限放宽:目标分支独有提交可能被覆盖,建议保持 backup_on_demand。
                </div>
              </div>
            </div>
          </a-space>
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
defineOptions({ name: 'SyncTaskList' })

import { onMounted, onActivated, ref, reactive, computed, watch } from 'vue'
import {
  PlusOutlined,
  PlayCircleOutlined,
  EditOutlined,
  DeleteOutlined,
  ArrowRightOutlined,
  SearchOutlined,
  ReloadOutlined,
} from '@ant-design/icons-vue'
import { useSyncTaskStore } from '@/stores/syncTask'
import { useRepoStore } from '@/stores/repo'
import { useProjectStore } from '@/stores/project'
import type { SyncTask } from '@/types'
import type { TablePaginationConfig } from 'ant-design-vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import MetricStrip from '@/components/common/MetricStrip.vue'
import { notifySuccess, notifyError, notifyWarning } from '@/utils/notify'
import { makeRepoFilter } from '@/utils/repoFilter'
import { STATUS } from '@/constants/status'
import { useRoute, useRouter } from 'vue-router'

const route = useRoute()
const router = useRouter()
const taskStore = useSyncTaskStore()
const repoStore = useRepoStore()
const projectStore = useProjectStore()
const dialogVisible = ref(false)
const dialogTitle = ref('')
const editingKey = ref('')

// -- Filters --
const filters = reactive({
  search: '',
  status: undefined as string | undefined,
  repo_key: undefined as string | undefined,
  project_id: (projectStore.currentId || undefined) as number | undefined,
})

// 顶栏切换项目：列表跟随过滤（0=全部项目）。
watch(
  () => projectStore.currentId,
  (id) => {
    filters.project_id = id || undefined
    currentPage.value = 1
    loadTasks()
    clearSelection()
  },
)

// -- Pagination state --
const currentPage = ref(1)
const pageSize = ref(10)

// -- Row selection --
const selectedRowKeys = ref<string[]>([])

function onSelectChange(keys: string[]) {
  selectedRowKeys.value = keys
}

function clearSelection() {
  selectedRowKeys.value = []
}

// -- Computed stats (单次遍历) --
const taskStats = computed(() => {
  let success = 0, running = 0, failed = 0, partial = 0, unknown = 0
  for (const t of taskStore.tasks) {
    if (t.last_status === STATUS.Success) success++
    else if (t.last_status === STATUS.Running) running++
    else if (t.last_status === STATUS.Failed) failed++
    else if (t.last_status === STATUS.Partial) partial++ // #56:不混入成功/失败
    else if (t.last_status === STATUS.Unknown) unknown++
  }
  return { success, running, failed, partial, unknown }
})
const successCount = computed(() => taskStats.value.success)
// #56:partial/unknown 只在 >0 时上卡,避免常态下多两个 0 噪音
const partialCount = computed(() => taskStats.value.partial)
const unknownCount = computed(() => taskStats.value.unknown)
const runningCount = computed(() => taskStats.value.running)
const failedCount = computed(() => taskStats.value.failed)

// -- Columns --
const columns = [
  { title: '任务名称', key: 'name', dataIndex: 'name', width: 180, ellipsis: true },
  { title: '项目', key: 'project', width: 120 },
  { title: '仓库', key: 'repos', width: 260 },
  { title: '分支', key: 'branches', width: 180 },
  { title: '模式', key: 'mode', width: 90, align: 'center' as const },
  { title: '状态', key: 'status', width: 90, align: 'center' as const },
  { title: '最后运行', key: 'last_run', width: 140 },
  { title: '操作', key: 'actions', width: 120, fixed: 'right' as const },
]

// -- Pagination config --
const paginationConfig = computed(() => ({
  current: currentPage.value,
  pageSize: pageSize.value,
  total: taskStore.total,
  showSizeChanger: true,
  showTotal: (total: number) => `共 ${total} 条`,
}))

// -- Filter / search helpers --
const filterRepoOption = makeRepoFilter(() => repoStore.repos)

// 预计算 repoKey → repoName 的 Map,避免模板循环中 O(n×m) 逐次 find
const repoNameMap = computed(() => {
  const map = new Map<string, string>()
  for (const r of repoStore.repos) {
    map.set(r.key, r.name)
  }
  return map
})
function getRepoName(key: string): string {
  return repoNameMap.value.get(key) || key.substring(0, 8) + '...'
}

function projectName(id?: number): string {
  if (!id) return '默认项目'
  return projectStore.projects.find((p) => p.id === id)?.name || `#${id}`
}

function buildParams() {
  return {
    page: currentPage.value,
    page_size: pageSize.value,
    ...(filters.search ? { search: filters.search } : {}),
    ...(filters.status ? { status: filters.status } : {}),
    ...(filters.repo_key ? { repo_key: filters.repo_key } : {}),
    ...(filters.project_id ? { project_id: filters.project_id } : {}),
  }
}

async function loadTasks() {
  try {
    await taskStore.fetchTasks(buildParams())
  } catch (e) {
    notifyError(e, '加载任务列表失败')
  }
}

function handleSearch() {
  currentPage.value = 1
  loadTasks()
  clearSelection()
}

function handleRefresh() {
  loadTasks()
  clearSelection()
}

function handleTableChange(pagination: TablePaginationConfig) {
  currentPage.value = pagination.current || 1
  pageSize.value = pagination.pageSize || 10
  loadTasks()
  clearSelection()
}

// -- Form data --
const formData = reactive({
  name: '',
  project_id: 0 as number,
  source_repo_key: '',
  source_branch: 'main',
  target_repo_key: '',
  target_branch: 'main',
  sync_mode: 'single',
  cron: '',
  git_tags: false,
  git_force: false,
  force_push_policy: 'block' as 'allow' | 'block' | 'backup_on_demand',
})

const forcePushOptions = [
  { label: 'block — 分支有分歧时拒绝覆盖', value: 'block' },
  { label: 'backup_on_demand — 覆盖前自动快照', value: 'backup_on_demand' },
  { label: 'allow — 允许 force 覆盖(危险)', value: 'allow' },
]

/** 编辑时记录的原始策略;空=新建 */
const previewFrom = ref('block')
const policyPreview = ref(false)
const previewRiskUp = computed(() => {
  const rank: Record<string, number> = { block: 2, backup_on_demand: 1, allow: 0 }
  return rank[formData.force_push_policy] < rank[previewFrom.value]
})

function policyRisk(p: string) {
  switch (p) {
    case 'block':
      return { color: 'green', note: '最安全:目标分支有源没有的提交时直接失败,不覆盖。' }
    case 'backup_on_demand':
      return { color: 'orange', note: '覆盖前自动打目标分支快照 bundle,可回滚。' }
    default:
      return { color: 'red', note: '危险:强制覆盖目标独有提交,不可恢复。' }
  }
}

watch(
  () => formData.force_push_policy,
  () => {
    policyPreview.value = editingKey.value !== '' && formData.force_push_policy !== previewFrom.value
  },
)

const cronPresets = [
  { label: '每5分钟', value: '*/5 * * * *' },
  { label: '每小时', value: '0 * * * *' },
  { label: '每天凌晨', value: '0 0 * * *' },
  { label: '每周一', value: '0 0 * * 1' },
  { label: '每30分钟', value: '*/30 * * * *' },
]

// -- Lifecycle --
onMounted(async () => {
  await loadTasks()
  repoStore.fetchRepos().catch((e) => notifyError(e, '加载仓库失败'))
  // 支持 /sync?edit=<taskKey> 深链(仓库详情页"编辑"按钮跳转目标)
  const editKey = route.query.edit as string | undefined
  if (editKey) {
    const task = taskStore.tasks.find((t) => t.key === editKey)
    if (task) openEdit(task)
    else notifyWarning(`未找到任务 ${editKey}`)
    router.replace({ query: {} }) // 清掉参数,避免刷新重复弹窗
  }
})

// keep-alive 缓存页:每次切回刷新任务列表
onActivated(() => {
  loadTasks()
})

// -- CRUD actions --
function openCreate() {
  dialogTitle.value = '创建任务'
  editingKey.value = ''
  Object.assign(formData, {
    name: '', project_id: projectStore.currentId || 0,
    source_repo_key: '', source_branch: 'main',
    target_repo_key: '', target_branch: 'main', sync_mode: 'single',
    cron: '', git_tags: false, git_force: false,
    force_push_policy: 'block',
  })
  previewFrom.value = 'block'
  policyPreview.value = false
  dialogVisible.value = true
}

function openEdit(task: SyncTask) {
  dialogTitle.value = '编辑任务'
  editingKey.value = task.key
  Object.assign(formData, {
    name: task.name,
    project_id: task.project_id || 0,
    source_repo_key: task.source_repo_key,
    source_branch: task.source_branch,
    target_repo_key: task.target_repo_key,
    target_branch: task.target_branch,
    sync_mode: task.sync_mode,
    cron: task.cron,
    git_tags: task.git_tags,
    git_force: task.git_force,
    force_push_policy: (task.force_push_policy as 'allow' | 'block' | 'backup_on_demand') || 'block',
  })
  previewFrom.value = formData.force_push_policy
  policyPreview.value = false
  dialogVisible.value = true
}

async function handleSubmit() {
  if (!formData.name || !formData.source_repo_key || !formData.target_repo_key) {
    notifyWarning('请填写必填字段')
    return
  }
  try {
    const payload = { ...formData }
    if (editingKey.value) {
      // 项目归属不可搬迁：更新请求不携带 project_id。
      delete (payload as { project_id?: number }).project_id
      await taskStore.updateTask({ key: editingKey.value, ...payload })
      notifySuccess('更新任务成功')
    } else {
      if (!payload.project_id) delete (payload as { project_id?: number }).project_id
      await taskStore.createTask(payload)
      notifySuccess('创建任务成功')
    }
    dialogVisible.value = false
    clearSelection()
  } catch (e) {
    notifyError(e, '保存任务失败')
  }
}

async function handleDelete(key: string) {
  try {
    await taskStore.deleteTask(key)
    notifySuccess('删除任务成功')
  } catch (e) {
    notifyError(e, '删除任务失败')
  }
  clearSelection()
}

async function handleRun(key: string) {
  try {
    await taskStore.runTask(key)
    notifySuccess('任务已启动')
  } catch (e) {
    notifyError(e, '启动任务失败')
  }
}

async function handleBatchDelete() {
  try {
    const { succeeded, failed } = await taskStore.batchDelete(selectedRowKeys.value)
    if (succeeded > 0) notifySuccess(`成功删除 ${succeeded} 个任务`)
    if (failed > 0) notifyError(`有 ${failed} 个任务删除失败`)
  } catch (e) {
    notifyError(e, '批量删除失败')
  }
  selectedRowKeys.value = []
}
</script>

<style scoped lang="scss">
@import '@/styles/variables.scss';

// 公共样式(page-container/header/stats/filter-bar/batch-bar 等)统一使用 global.scss

.batch-info {
  font-size: 14px;
  color: $text-primary;

  strong {
    color: $primary;
  }
}

// -- Table cell styles --
.task-name {
  font-weight: 500;
  color: $text-primary;
}

.repo-pair {
  display: flex;
  align-items: center;
}

.repo-key {
  display: inline-block;
  padding: 1px 6px;
  background: #F5F5F5;
  border-radius: $radius-sm;
  font-size: 12px;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
  color: $text-primary;
}

.branch-tag {
  font-size: 12px;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
}

.time-text {
  color: $text-secondary;
  font-size: 13px;
}

// -- Cron presets --
.cron-presets {
  margin-top: 8px;
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.preset-label {
  font-size: 12px;
  color: $text-secondary;
}

.cron-preset-tag {
  cursor: pointer;
  font-size: 12px;
  transition: all 0.2s;

  &:hover {
    color: $primary;
    border-color: $primary;
  }
}

// -- Responsive --
@media (max-width: 1200px) {
  .stats-row {
    grid-template-columns: repeat(2, 1fr);
  }
}

@media (max-width: 768px) {
  .filter-bar {
    flex-direction: column;
    align-items: stretch;
  }

  .filter-input,
  .filter-select {
    width: 100%;
  }
}

.policy-preview {
  margin-top: 8px;
  padding: 10px 12px;
  border: 1px solid #f0d0a0;
  border-radius: 6px;
  background: #fffbe6;
}
.preview-title {
  font-weight: 500;
  font-size: 12px;
  color: #8c6a2a;
  margin-bottom: 6px;
}
.preview-diff {
  display: flex;
  align-items: center;
  margin-bottom: 6px;
}
.preview-note {
  font-size: 12px;
  color: #666;
}
.preview-warn {
  margin-top: 6px;
  font-size: 12px;
  color: #cf1322;
  font-weight: 500;
}
</style>
