<template>
  <div class="page-container migration-list">
    <PageHeader title="仓库搬迁" subtitle="跨平台仓库与元数据双写搬迁：预检 → 双写 → 校验 → 切换 → 回滚">
      <template #actions>
        <a-button :loading="loading" @click="loadCampaigns()">刷新</a-button>
        <a-button v-if="canCreate" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建搬迁
        </a-button>
      </template>
    </PageHeader>

    <a-alert
      v-if="loadError"
      type="error"
      show-icon
      :message="loadError"
      class="list-alert"
    />

    <div class="content-card">
      <a-table
        :data-source="filteredCampaigns"
        :columns="columns"
        :loading="loading"
        :pagination="{ pageSize: 20, hideOnSinglePage: true }"
        :locale="{ emptyText: '还没有搬迁活动' }"
        :scroll="{ x: 1000 }"
        row-key="id"
        size="middle"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'name'">
            <div class="campaign-name">{{ record.name }}</div>
            <div class="muted mono">{{ record.key }}</div>
          </template>
          <template v-else-if="column.key === 'project'">
            {{ projectName(record.project_id) }}
          </template>
          <template v-else-if="column.key === 'platforms'">
            <a-space :size="4" wrap>
              <a-tag color="orange">{{ platformName(record.source_platform_id) }}</a-tag>
              <ArrowRightOutlined class="platform-arrow" />
              <a-tag color="blue">{{ platformName(record.target_platform_id) }}</a-tag>
            </a-space>
          </template>
          <template v-else-if="column.key === 'phase'">
            <a-tag :color="phaseColor(record.phase)">{{ phaseLabel(record.phase) }}</a-tag>
          </template>
          <template v-else-if="column.key === 'created'">
            {{ formatDate(record.created_at) }}
          </template>
          <template v-else-if="column.key === 'actions'">
            <a-button type="link" size="small" @click="goDetail(record.id)">查看详情</a-button>
          </template>
        </template>
      </a-table>
    </div>

    <a-modal
      v-model:open="createOpen"
      title="新建搬迁活动"
      ok-text="创建"
      cancel-text="取消"
      :confirm-loading="creating"
      :mask-closable="false"
      width="620px"
      @ok="submitCreate"
    >
      <a-form layout="vertical">
        <a-form-item label="活动名称" required>
          <a-input v-model:value="createForm.name" placeholder="如：GitLab A → GitLab B 搬迁" :maxlength="200" />
        </a-form-item>

        <a-form-item label="描述">
          <a-textarea v-model:value="createForm.description" :rows="2" placeholder="搬迁背景与范围说明（可选）" />
        </a-form-item>

        <a-form-item label="所属项目" required>
          <a-select v-model:value="createForm.project_id" placeholder="默认项目" style="width: 100%">
            <a-select-option
              v-for="p in projectStore.projects"
              :key="p.id"
              :value="p.id"
              :disabled="!auth.canWriteProject(p.id)"
            >
              {{ p.name }}
            </a-select-option>
          </a-select>
        </a-form-item>

        <a-alert
          v-if="!platformsLoading && gitlabPlatforms.length === 0"
          type="warning"
          show-icon
          message="未找到 GitLab 平台，请先到「平台管理」添加 GitLab 平台后再创建搬迁。"
          class="form-alert"
        />

        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="源平台（GitLab）" required>
              <a-select
                v-model:value="createForm.source_platform_id"
                placeholder="选择源 GitLab 平台"
                :loading="platformsLoading"
                allow-clear
                style="width: 100%"
              >
                <a-select-option v-for="p in gitlabPlatforms" :key="p.id" :value="p.id">
                  {{ p.name }}（{{ platformUrl(p) }}）
                </a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="目标平台（GitLab）" required>
              <a-select
                v-model:value="createForm.target_platform_id"
                placeholder="选择目标 GitLab 平台"
                :loading="platformsLoading"
                allow-clear
                style="width: 100%"
              >
                <a-select-option v-for="p in gitlabPlatforms" :key="p.id" :value="p.id">
                  {{ p.name }}（{{ platformUrl(p) }}）
                </a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
        </a-row>

        <a-form-item label="回调地址（callback_url）" required>
          <a-input v-model:value="createForm.callback_url" placeholder="https://ferry.example/api/webhook/receive/{repo_key}" />
          <div class="hint">prepare 会把它注册为源仓 webhook 回调（源 GitLab 必须可达）；多仓库活动请保留 {repo_key} 占位符，prepare 会替换为每个源仓的 key。</div>
        </a-form-item>

        <a-form-item label="元数据类型（metadata_types）">
          <a-select
            v-model:value="createForm.metadata_types"
            mode="multiple"
            allow-clear
            placeholder="选择需要双写搬迁的元数据类型；留空仅同步 Git refs"
            :options="metadataTypeOptions"
            style="width: 100%"
          />
        </a-form-item>

        <a-form-item label="种子策略（seed_strategy）">
          <a-select v-model:value="createForm.seed_strategy" style="width: 100%">
            <a-select-option value="api_replay">api_replay（API 回放种子）</a-select-option>
          </a-select>
          <div class="hint">当前仅支持 api_replay。</div>
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { PlusOutlined, ArrowRightOutlined } from '@ant-design/icons-vue'
import PageHeader from '@/components/common/PageHeader.vue'
import { useAuthStore } from '@/stores/auth'
import { useProjectStore } from '@/stores/project'
import { platformApi, type Platform } from '@/api/platform'
import { migrationApi, type MigrationCampaign } from '@/api/migration'
import { notifyError, notifySuccess } from '@/utils/notify'
import { formatDate } from '@/utils'

defineOptions({ name: 'MigrationList' })

const router = useRouter()
const auth = useAuthStore()
const projectStore = useProjectStore()

// ===== 阶段展示 =====
const PHASE_META: Record<string, { label: string; color: string }> = {
  prepare: { label: '准备中', color: 'default' },
  dual_write: { label: '双写中', color: 'blue' },
  verifying: { label: '校验中', color: 'cyan' },
  cutover: { label: '切换中', color: 'orange' },
  completed: { label: '已完成', color: 'green' },
  rolled_back: { label: '已回滚', color: 'volcano' },
  failed: { label: '失败', color: 'red' },
}
function phaseLabel(phase: string) {
  return PHASE_META[phase]?.label || phase || '-'
}
function phaseColor(phase: string) {
  return PHASE_META[phase]?.color || 'default'
}

// ===== 元数据类型 =====
const metadataTypeOptions = [
  { label: 'label — 标签', value: 'label' },
  { label: 'milestone — 里程碑', value: 'milestone' },
  { label: 'issue — Issue', value: 'issue' },
  { label: 'issue_comment — Issue 评论', value: 'issue_comment' },
  { label: 'pull_request — Pull/Merge Request', value: 'pull_request' },
  { label: 'cr_comment — 评审评论', value: 'cr_comment' },
  { label: 'release — Release', value: 'release' },
  { label: 'wiki_page — Wiki 页面', value: 'wiki_page' },
  { label: 'protected_branch — 保护分支', value: 'protected_branch' },
  { label: 'member — 成员', value: 'member' },
  { label: 'setting — 仓库设置', value: 'setting' },
]
const ALL_METADATA_TYPES = metadataTypeOptions.map((o) => o.value)

// ===== 列表数据 =====
const columns = [
  { title: '活动', key: 'name', width: 280 },
  { title: '项目', key: 'project', width: 140 },
  { title: '平台（源 → 目标）', key: 'platforms', width: 260 },
  { title: '阶段', key: 'phase', width: 110 },
  { title: '创建时间', key: 'created', width: 180 },
  { title: '操作', key: 'actions', width: 110 },
]

const campaigns = ref<MigrationCampaign[]>([])
const platforms = ref<Platform[]>([])
const loading = ref(false)
const platformsLoading = ref(false)
const loadError = ref('')

const filteredCampaigns = computed(() => {
  // 顶栏项目切换器：0=全部项目。
  if (!projectStore.currentId) return campaigns.value
  return campaigns.value.filter((c) => c.project_id === projectStore.currentId)
})

const platformById = computed<Record<number, Platform>>(() =>
  Object.fromEntries(platforms.value.map((p) => [p.id, p])),
)
const gitlabPlatforms = computed(() =>
  platforms.value.filter((p) => (p.type || '').toLowerCase() === 'gitlab'),
)

function platformName(id: number): string {
  const p = platformById.value[id]
  return p ? p.name || `#${id}` : id ? `#${id}` : '-'
}
function platformUrl(p: Platform): string {
  return p.instance_url || p.instanceUrl || p.api_url || p.apiUrl || '-'
}
function projectName(id: number): string {
  const p = projectStore.projects.find((item) => item.id === id)
  if (p) return p.name
  return id ? `#${id}` : '默认项目'
}

const canCreate = computed(() =>
  auth.canWrite || projectStore.projects.some((p) => auth.canWriteProject(p.id)),
)

async function loadPlatforms() {
  platformsLoading.value = true
  try {
    const data = await platformApi.list()
    platforms.value = data.platforms || []
  } catch (e) {
    notifyError(e, '加载平台列表失败')
  } finally {
    platformsLoading.value = false
  }
}

async function loadCampaigns() {
  loading.value = true
  loadError.value = ''
  try {
    const data = await migrationApi.list({ limit: 500 })
    campaigns.value = data.list || []
  } catch (e) {
    loadError.value = (e as Error)?.message || '加载搬迁活动失败'
    notifyError(e, '加载搬迁活动失败')
  } finally {
    loading.value = false
  }
}

function goDetail(id: number) {
  router.push(`/migration/${id}`)
}

// ===== 新建 =====
const createOpen = ref(false)
const creating = ref(false)

function emptyCreateForm() {
  return {
    project_id: 0,
    name: '',
    description: '',
    source_platform_id: undefined as number | undefined,
    target_platform_id: undefined as number | undefined,
    callback_url: '',
    metadata_types: [...ALL_METADATA_TYPES],
    seed_strategy: 'api_replay',
  }
}
const createForm = reactive(emptyCreateForm())

function defaultProjectId(): number {
  const cur = projectStore.currentId
  if (cur && auth.canWriteProject(cur)) return cur
  const writable = projectStore.projects.find((p) => auth.canWriteProject(p.id))
  if (writable) return writable.id
  return cur || projectStore.projects[0]?.id || 0
}

function openCreate() {
  Object.assign(createForm, emptyCreateForm(), { project_id: defaultProjectId() })
  createOpen.value = true
}

async function submitCreate() {
  if (!createForm.name.trim()) {
    notifyError('请填写活动名称')
    return
  }
  if (!createForm.source_platform_id) {
    notifyError('请选择源 GitLab 平台')
    return
  }
  if (!createForm.target_platform_id) {
    notifyError('请选择目标 GitLab 平台')
    return
  }
  if (!createForm.callback_url.trim()) {
    notifyError('请填写回调地址 callback_url')
    return
  }
  creating.value = true
  try {
    const data = await migrationApi.create({
      ...(createForm.project_id ? { project_id: createForm.project_id } : {}),
      name: createForm.name.trim(),
      description: createForm.description.trim(),
      source_platform_id: createForm.source_platform_id,
      target_platform_id: createForm.target_platform_id,
      callback_url: createForm.callback_url.trim(),
      metadata_types: [...createForm.metadata_types],
      seed_strategy: createForm.seed_strategy || 'api_replay',
    })
    createOpen.value = false
    notifySuccess(`搬迁活动「${data.campaign?.name || createForm.name.trim()}」已创建`)
    await loadCampaigns()
  } catch (e) {
    notifyError(e, '创建搬迁活动失败')
  } finally {
    creating.value = false
  }
}

onMounted(() => {
  if (!projectStore.loaded) void projectStore.fetchProjects()
  void loadPlatforms()
  void loadCampaigns()
})
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.migration-list {
  padding: 20px;
}

.list-alert {
  margin-bottom: 12px;
}

.content-card {
  padding: 0;
}

.campaign-name {
  font-weight: 600;
  color: $text-primary;
}

.muted {
  color: $text-tertiary;
}

.mono {
  font-family: monospace;
  font-size: 12px;
  word-break: break-all;
}

.platform-arrow {
  color: $text-tertiary;
  font-size: 12px;
}

.form-alert {
  margin-bottom: 16px;
}

.hint {
  margin-top: 4px;
  font-size: 12px;
  color: $text-tertiary;
}
</style>
