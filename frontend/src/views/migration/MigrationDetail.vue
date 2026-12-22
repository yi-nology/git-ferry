<template>
  <div class="page-container migration-detail">
    <template v-if="loading && !campaign">
      <div class="loading-wrap">
        <a-spin size="large" />
      </div>
    </template>

    <template v-else-if="!campaign">
      <a-alert type="error" show-icon :message="loadError || '搬迁活动不存在或无权访问'" />
      <div class="error-actions">
        <a-button @click="router.push('/migration')">返回列表</a-button>
      </div>
    </template>

    <template v-else>
      <PageHeader :title="campaign.name" :subtitle="campaign.description || `搬迁活动 ${campaign.key}`">
        <template #actions>
          <a-button @click="router.push('/migration')">返回列表</a-button>
          <a-button :loading="refreshing" @click="manualRefresh">刷新</a-button>
        </template>
      </PageHeader>

      <a-alert
        v-if="!canWrite"
        type="info"
        show-icon
        message="当前账号对该项目仅有只读权限，写操作按钮已隐藏（后端仍会做权威校验）。"
        class="block"
      />

      <!-- 活动信息 + 阶段动作 -->
      <div class="content-card block">
        <div class="card-header">
          <div class="card-title">
            <span>活动信息</span>
            <a-tag :color="phaseColor(campaign.phase)">{{ phaseLabel(campaign.phase) }}</a-tag>
          </div>
          <a-space v-if="canWrite" wrap>
            <a-button
              size="small"
              :loading="actionLoading === 'prepare'"
              :disabled="hasActionLoading"
              title="执行预检 + Git/元数据种子（prepare）"
              @click="doPrepare"
            >
              准备(prepare)
            </a-button>
            <a-button
              size="small"
              :loading="actionLoading === 'verify'"
              :disabled="hasActionLoading"
              title="执行一致性校验（verify）"
              @click="doVerify"
            >
              校验(verify)
            </a-button>
            <a-button
              size="small"
              type="primary"
              :loading="actionLoading === 'cutover'"
              :disabled="hasActionLoading"
              title="冻结源仓并切换目标仓（cutover）"
              @click="openCutover"
            >
              切换(cutover)
            </a-button>
            <a-button
              size="small"
              danger
              :loading="actionLoading === 'rollback'"
              :disabled="hasActionLoading"
              title="回滚搬迁（rollback）"
              @click="openRollback"
            >
              回滚(rollback)
            </a-button>
          </a-space>
        </div>
        <div class="card-body info-body">
          <a-descriptions :column="3" size="small" bordered>
            <a-descriptions-item label="活动 Key">
              <code>{{ campaign.key }}</code>
            </a-descriptions-item>
            <a-descriptions-item label="所属项目">{{ projectName(campaign.project_id) }}</a-descriptions-item>
            <a-descriptions-item label="创建人">{{ campaign.created_by || '-' }}</a-descriptions-item>

            <a-descriptions-item label="源平台">
              <a-tag color="orange">{{ platformName(campaign.source_platform_id) }}</a-tag>
            </a-descriptions-item>
            <a-descriptions-item label="目标平台">
              <a-tag color="blue">{{ platformName(campaign.target_platform_id) }}</a-tag>
            </a-descriptions-item>
            <a-descriptions-item label="当前阶段">
              <a-tag :color="phaseColor(campaign.phase)">{{ phaseLabel(campaign.phase) }}</a-tag>
            </a-descriptions-item>

            <a-descriptions-item label="创建时间">{{ formatDate(campaign.created_at) }}</a-descriptions-item>
            <a-descriptions-item label="开始时间">{{ formatDate(campaign.started_at) }}</a-descriptions-item>
            <a-descriptions-item label="完成时间">{{ formatDate(campaign.completed_at) }}</a-descriptions-item>

            <a-descriptions-item label="描述" :span="3">
              {{ campaign.description || '-' }}
            </a-descriptions-item>

            <a-descriptions-item label="策略" :span="3">
              <template v-if="policy">
                <div class="policy-row">
                  <span class="muted">元数据类型：</span>
                  <template v-if="policy.metadata_types && policy.metadata_types.length">
                    <a-tag v-for="t in policy.metadata_types" :key="t" color="blue">{{ t }}</a-tag>
                  </template>
                  <span v-else class="muted">仅 Git refs（未启用元数据双写）</span>
                </div>
                <div class="policy-meta">
                  <span>种子策略：{{ policy.seed_strategy || 'api_replay' }}</span>
                  <span>删除传播：{{ policy.propagate_deletes ? '开启' : '关闭' }}</span>
                  <span>回扫间隔：{{ policy.sweep_interval_sec ? `${policy.sweep_interval_sec} 秒` : '-' }}</span>
                  <span>强推策略：{{ policy.force_push_policy || '-' }}</span>
                  <span>允许豁免：{{ policy.allow_waivers === false ? '否' : '是' }}</span>
                </div>
                <div v-if="policy.callback_url" class="policy-callback">
                  回调地址：<code>{{ policy.callback_url }}</code>
                </div>
              </template>
              <span v-else class="muted">{{ campaign.policy || '默认策略' }}</span>
            </a-descriptions-item>
          </a-descriptions>
        </div>
      </div>

      <!-- 仓库对 -->
      <div class="content-card block">
        <div class="card-header">
          <div class="card-title">
            <span>仓库对</span>
            <span class="count">{{ repos.length }}</span>
          </div>
          <a-space>
            <a-button size="small" :loading="reposLoading" @click="loadRepos()">刷新</a-button>
            <a-button v-if="canWrite" size="small" type="primary" @click="openAddRepo">
              <template #icon><PlusOutlined /></template>
              添加仓库对
            </a-button>
          </a-space>
        </div>
        <div class="card-body">
          <a-table
            :data-source="repos"
            :columns="repoColumns"
            :loading="reposLoading"
            :pagination="false"
            :locale="{ emptyText: '尚未添加仓库对' }"
            :scroll="{ x: 1100 }"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'source'">
                <code>{{ record.source_repo_key }}</code>
                <div v-if="record.sync_task_key" class="muted small">同步任务：{{ record.sync_task_key }}</div>
              </template>
              <template v-else-if="column.key === 'target'">
                <div class="target-key">{{ targetDisplay(record) }}</div>
                <div class="muted small">{{ record.target_owner }}/{{ record.target_name }}</div>
              </template>
              <template v-else-if="column.key === 'state'">
                <a-tag :color="stateColor(record.state)">{{ stateLabel(record.state) }}</a-tag>
              </template>
              <template v-else-if="column.key === 'writable'">
                <a-tag :color="record.target_writable ? 'green' : 'default'">
                  {{ record.target_writable ? '可写' : '不可写' }}
                </a-tag>
                <div v-if="record.source_frozen_at" class="muted small">
                  源仓冻结 {{ formatDate(record.source_frozen_at) }}
                </div>
              </template>
              <template v-else-if="column.key === 'parity'">
                <a-tag :color="paritySummary(record).color">{{ paritySummary(record).label }}</a-tag>
                <div v-if="record.parity_checked_at" class="muted small">
                  {{ formatTime(record.parity_checked_at) }}
                </div>
              </template>
              <template v-else-if="column.key === 'last_error'">
                <span v-if="record.last_error" class="error-text">{{ record.last_error }}</span>
                <span v-else class="muted">—</span>
              </template>
              <template v-else-if="column.key === 'actions'">
                <a-button type="link" size="small" @click="selectRepoForParity(record.id)">
                  查看一致性
                </a-button>
              </template>
            </template>
          </a-table>
        </div>
      </div>

      <!-- 一致性报告 + 豁免 -->
      <div ref="paritySectionRef" class="content-card block">
        <div class="card-header">
          <div class="card-title">一致性报告</div>
          <a-space wrap>
            <a-select
              :value="selectedRepoId || undefined"
              size="small"
              style="min-width: 280px"
              placeholder="选择仓库对"
              :options="repoSelectOptions"
              @change="onRepoSelect"
            />
            <a-button size="small" :loading="parityLoading" :disabled="!selectedRepoId" @click="reloadParity">
              刷新报告
            </a-button>
            <a-button
              v-if="canWrite"
              size="small"
              type="primary"
              :disabled="!selectedRepoId"
              @click="openWaiverModal"
            >
              豁免阻塞项
            </a-button>
          </a-space>
        </div>
        <div class="card-body parity-body">
          <a-empty v-if="!selectedRepoId" description="请先添加仓库对" />

          <template v-else>
            <a-alert v-if="parityError" type="info" show-icon :message="parityError" class="parity-alert" />

            <a-spin :spinning="parityLoading">
              <template v-if="parity">
                <div class="parity-summary">
                  <a-tag :color="parity.passed ? 'green' : 'red'">
                    {{ parity.passed ? '通过' : '未通过' }}
                  </a-tag>
                  <a-tag color="red">阻塞 {{ parity.blocking?.length || 0 }}</a-tag>
                  <a-tag color="orange">告警 {{ parity.warnings?.length || 0 }}</a-tag>
                  <a-tag color="blue">不支持 {{ parity.unsupported?.length || 0 }}</a-tag>
                  <a-tag v-if="parity.stale" color="orange">已过期</a-tag>
                  <span class="muted small">生成于 {{ formatDate(parity.generated_at) }}</span>
                </div>

                <div v-if="parity.blocking?.length" class="parity-lines blocking">
                  <div class="lines-title">阻塞项</div>
                  <ul>
                    <li v-for="(line, idx) in parity.blocking || []" :key="idx">{{ line }}</li>
                  </ul>
                </div>
                <div v-if="parity.warnings?.length" class="parity-lines warnings">
                  <div class="lines-title">告警项</div>
                  <ul>
                    <li v-for="(line, idx) in parity.warnings || []" :key="idx">{{ line }}</li>
                  </ul>
                </div>
                <div v-if="parity.unsupported?.length" class="parity-lines unsupported">
                  <div class="lines-title">不支持 / 能力降级</div>
                  <ul>
                    <li v-for="(line, idx) in parity.unsupported || []" :key="idx">{{ line }}</li>
                  </ul>
                </div>

                <a-table
                  :data-source="parity.checks || []"
                  :columns="checkColumns"
                  :pagination="{ pageSize: 20, hideOnSinglePage: true }"
                  :row-key="checkRowKey"
                  :locale="{ emptyText: '报告中无检查项' }"
                  size="small"
                >
                  <template #bodyCell="{ column, record }">
                    <template v-if="column.key === 'category'">
                      <code>{{ record.category }}</code>
                    </template>
                    <template v-else-if="column.key === 'status'">
                      <a-tag :color="checkStatusColor(record.status)">{{ checkStatusLabel(record.status) }}</a-tag>
                    </template>
                    <template v-else-if="column.key === 'detail'">
                      <span :class="{ 'muted': !record.detail }">{{ record.detail || '—' }}</span>
                    </template>
                  </template>
                </a-table>
              </template>
              <a-empty
                v-else-if="!parityLoading && !parityError"
                description="尚未生成一致性报告，执行「校验」后生成"
              />
            </a-spin>

            <div class="waiver-section">
              <div class="section-head">
                <div class="section-title">
                  豁免项
                  <span class="count">{{ waivers.length }}</span>
                </div>
                <span class="muted small">
                  仅非 refs / mapping / iid 类检查项可豁免；豁免在下次校验后生效
                </span>
              </div>
              <a-table
                :data-source="waivers"
                :columns="waiverColumns"
                :loading="waiversLoading"
                :pagination="false"
                :locale="{ emptyText: '暂无豁免项' }"
                row-key="id"
                size="small"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'created'">
                    {{ formatDate(record.created_at) }}
                  </template>
                  <template v-else-if="column.key === 'actions'">
                    <a-popconfirm
                      v-if="canWrite"
                      title="撤销该豁免？撤销后需重新校验才会反映到报告中。"
                      ok-text="撤销"
                      cancel-text="取消"
                      @confirm="deleteWaiver(record)"
                    >
                      <a-button
                        type="link"
                        size="small"
                        danger
                        :loading="waiverDeleting === waiverRowKey(record)"
                      >
                        撤销
                      </a-button>
                    </a-popconfirm>
                    <span v-else class="muted">—</span>
                  </template>
                </template>
              </a-table>
            </div>
          </template>
        </div>
      </div>

      <!-- 执行记录 -->
      <div class="content-card block">
        <div class="card-header">
          <div class="card-title">
            <span>执行记录</span>
            <span class="count">{{ runs.length }}</span>
          </div>
          <a-button size="small" :loading="runsLoading" @click="loadRuns()">刷新</a-button>
        </div>
        <div class="card-body">
          <a-table
            :data-source="runs"
            :columns="runColumns"
            :loading="runsLoading"
            :pagination="{ pageSize: 10, hideOnSinglePage: true }"
            :locale="{ emptyText: '暂无执行记录' }"
            :scroll="{ x: 1100 }"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'kind'">
                <a-tag>{{ runKindLabel(record.kind) }}</a-tag>
              </template>
              <template v-else-if="column.key === 'repo'">
                {{ repoLabel(record.repo_id) }}
              </template>
              <template v-else-if="column.key === 'status'">
                <a-tag :color="runStatusColor(record.status)">{{ runStatusLabel(record.status) }}</a-tag>
              </template>
              <template v-else-if="column.key === 'summary'">
                <span v-if="record.summary">{{ record.summary }}</span>
                <span v-else class="muted">—</span>
              </template>
              <template v-else-if="column.key === 'error'">
                <span v-if="record.error" class="error-text">{{ record.error }}</span>
                <span v-else class="muted">—</span>
              </template>
              <template v-else-if="column.key === 'duration'">
                {{ formatDuration(record.duration_ms) }}
              </template>
              <template v-else-if="column.key === 'created'">
                {{ formatDate(record.created_at) }}
              </template>
            </template>
          </a-table>
        </div>
      </div>

      <!-- 添加仓库对 -->
      <a-modal
        v-model:open="addRepoOpen"
        title="添加仓库对"
        ok-text="添加"
        cancel-text="取消"
        :confirm-loading="addRepoSubmitting"
        :mask-closable="false"
        width="560px"
        @ok="submitAddRepo"
      >
        <a-form layout="vertical">
          <a-form-item label="源仓库" required>
            <a-select
              v-model:value="addRepoForm.source_repo_key"
              show-search
              placeholder="搜索并选择源仓库"
              :loading="repoOptionsLoading"
              :options="sourceRepoOptions"
              :filter-option="filterRepoOption"
              style="width: 100%"
              @change="onSourceRepoChange"
            />
            <div class="hint">源仓库需属于活动所属项目并具备写权限（后端做跨项目守卫）。</div>
          </a-form-item>
          <a-form-item label="目标 Owner" required>
            <a-input v-model:value="addRepoForm.target_owner" placeholder="目标平台命名空间 / 组 / 用户，如 my-org" />
          </a-form-item>
          <a-form-item label="目标仓库名" required>
            <a-input v-model:value="addRepoForm.target_name" placeholder="目标仓库名，如 my-repo" />
          </a-form-item>
        </a-form>
      </a-modal>

      <!-- 切换确认 -->
      <a-modal
        v-model:open="cutoverOpen"
        title="确认切换（cutover）"
        ok-text="确认切换"
        cancel-text="取消"
        :ok-button-props="{ danger: true }"
        :confirm-loading="actionLoading === 'cutover'"
        :mask-closable="false"
        @ok="doCutover"
      >
        <a-alert
          type="warning"
          show-icon
          message="切换会冻结源仓并由目标仓接管写入，请确认已完成双写观察与一致性校验。"
          description="仅在 verifying 阶段可执行；源仓归档后将变为只读。"
        />
        <ul class="confirm-list">
          <li>归档 / 冻结源仓库（源仓变为只读）</li>
          <li>执行最终追平与一致性门禁</li>
          <li>启用目标仓库写入，禁用搬迁同步任务并清理迁移触发规则</li>
          <li>任一步骤失败会自动尝试解冻源仓并恢复双写状态</li>
        </ul>
      </a-modal>

      <!-- 回滚确认 -->
      <a-modal
        v-model:open="rollbackOpen"
        title="回滚搬迁（rollback）"
        ok-text="确认回滚"
        cancel-text="取消"
        :ok-button-props="{ danger: true }"
        :confirm-loading="actionLoading === 'rollback'"
        :mask-closable="false"
        @ok="doRollback"
      >
        <a-alert
          type="warning"
          show-icon
          message="回滚将解冻源仓并恢复双写 / 目标只读状态。"
          description="请填写回滚原因，操作会写入审计日志与执行记录。"
        />
        <a-form layout="vertical" class="rollback-form">
          <a-form-item label="回滚原因" required>
            <a-textarea v-model:value="rollbackReason" :rows="3" placeholder="说明回滚原因（必填）" />
          </a-form-item>
        </a-form>
      </a-modal>

      <!-- 豁免阻塞项 -->
      <a-modal
        v-model:open="waiverOpen"
        title="豁免阻塞项"
        ok-text="登记豁免"
        cancel-text="取消"
        :ok-button-props="{ disabled: waiverSubmitDisabled }"
        :confirm-loading="waiverSubmitting"
        :mask-closable="false"
        width="600px"
        @ok="submitWaiver"
      >
        <a-alert
          type="warning"
          show-icon
          message="mapping / iid / refs 类检查项不可豁免"
          description="豁免只对当前仓库对生效；被豁免的失败项以告警形式保留，并在下次校验后反映到报告中。"
          class="modal-alert"
        />
        <a-form layout="vertical">
          <a-form-item label="从当前阻塞检查项选择">
            <a-select
              v-model:value="waiverPick"
              allow-clear
              placeholder="选择当前失败的检查项（可选，选后自动填入 category / key）"
              :options="failedCheckOptions"
              style="width: 100%"
              @change="onWaiverPick"
            />
          </a-form-item>
          <a-form-item label="检查类别（category）" required>
            <a-input v-model:value="waiverForm.category" placeholder="如 issue / release / label" />
          </a-form-item>
          <a-form-item label="检查对象（key）" required>
            <a-input v-model:value="waiverForm.key" placeholder="如 iid:123 或检查项 key" />
          </a-form-item>
          <a-form-item label="豁免原因（reason）" required>
            <a-textarea v-model:value="waiverForm.reason" :rows="3" placeholder="说明为什么可以豁免该检查项" />
          </a-form-item>
        </a-form>
        <a-alert
          v-if="waiverForbidden"
          type="error"
          show-icon
          :message="`category「${waiverForm.category}」不可豁免（mapping / iid / refs 为一致性底线）`"
        />
      </a-modal>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PlusOutlined } from '@ant-design/icons-vue'
import PageHeader from '@/components/common/PageHeader.vue'
import { useAuthStore } from '@/stores/auth'
import { useProjectStore } from '@/stores/project'
import { platformApi, type Platform } from '@/api/platform'
import { repoApi } from '@/api'
import {
  migrationApi,
  type CutoverReport,
  type MigrationCampaign,
  type MigrationPolicy,
  type MigrationRepo,
  type MigrationRun,
  type MigrationWaiver,
  type ParityCheck,
  type ParityReport,
} from '@/api/migration'
import { notifyError, notifySuccess, notifyWarning } from '@/utils/notify'
import { formatDate, formatTime } from '@/utils'
import type { Repo } from '@/types'

defineOptions({ name: 'MigrationDetail' })

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const projectStore = useProjectStore()

const campaignId = computed(() => Number(route.params.id) || 0)

// ===== 展示字典 =====
const PHASE_META: Record<string, { label: string; color: string }> = {
  prepare: { label: '准备中', color: 'default' },
  dual_write: { label: '双写中', color: 'blue' },
  verifying: { label: '校验中', color: 'cyan' },
  cutover: { label: '切换中', color: 'orange' },
  completed: { label: '已完成', color: 'green' },
  rolled_back: { label: '已回滚', color: 'volcano' },
  failed: { label: '失败', color: 'red' },
  pending: { label: '待准备', color: 'default' },
}
function phaseLabel(phase: string) {
  return PHASE_META[phase]?.label || phase || '-'
}
function phaseColor(phase: string) {
  return PHASE_META[phase]?.color || 'default'
}
function stateLabel(state: string) {
  return PHASE_META[state]?.label || state || '-'
}
function stateColor(state: string) {
  return PHASE_META[state]?.color || 'default'
}

const RUN_KIND_LABEL: Record<string, string> = {
  preflight: '预检',
  seed_git: 'Git 种子',
  seed_meta: '元数据种子',
  sweep: '回扫',
  verify: '校验',
  cutover: '切换',
  rollback: '回滚',
  cleanup: '清理',
}
function runKindLabel(kind: string) {
  return RUN_KIND_LABEL[kind] || kind || '-'
}
function runStatusLabel(status: string) {
  const m: Record<string, string> = { running: '执行中', success: '成功', failed: '失败' }
  return m[status] || status || '-'
}
function runStatusColor(status: string) {
  return status === 'success' ? 'green' : status === 'failed' ? 'red' : status === 'running' ? 'blue' : 'default'
}
function checkStatusLabel(status: string) {
  const m: Record<string, string> = { pass: '通过', fail: '失败', warn: '告警', skip: '跳过' }
  return m[status] || status || '-'
}
function checkStatusColor(status: string) {
  return status === 'pass' ? 'green' : status === 'fail' ? 'red' : status === 'warn' ? 'orange' : 'default'
}
function formatDuration(ms: number) {
  if (!ms || ms <= 0) return '-'
  if (ms < 1000) return `${ms} ms`
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`
  return `${Math.floor(ms / 60000)}m ${Math.round((ms % 60000) / 1000)}s`
}

// ===== 基础数据 =====
const loading = ref(true)
const refreshing = ref(false)
const loadError = ref('')
const campaign = ref<MigrationCampaign | null>(null)
const platforms = ref<Platform[]>([])
const repos = ref<MigrationRepo[]>([])
const runs = ref<MigrationRun[]>([])
const reposLoading = ref(false)
const runsLoading = ref(false)

const policy = computed<MigrationPolicy | null>(() => {
  if (!campaign.value?.policy) return null
  try {
    return JSON.parse(campaign.value.policy) as MigrationPolicy
  } catch {
    return null
  }
})

const canWrite = computed(() => {
  if (auth.canWrite) return true
  const projectId = campaign.value?.project_id || 0
  return projectId ? auth.canWriteProject(projectId) : false
})

const platformById = computed<Record<number, Platform>>(() =>
  Object.fromEntries(platforms.value.map((p) => [p.id, p])),
)
function platformName(id: number): string {
  const p = platformById.value[id]
  return p ? p.name || `#${id}` : id ? `#${id}` : '-'
}
function projectName(id: number): string {
  const p = projectStore.projects.find((item) => item.id === id)
  if (p) return p.name
  return id ? `#${id}` : '默认项目'
}

async function loadPlatforms() {
  try {
    const data = await platformApi.list()
    platforms.value = data.platforms || []
  } catch {
    // 平台名称仅用于展示，失败时回退显示 #id
  }
}

async function loadCampaign(notify = true) {
  if (!campaignId.value) {
    loadError.value = '无效的搬迁活动 ID'
    return
  }
  try {
    const data = await migrationApi.get(campaignId.value)
    campaign.value = data.campaign || null
    loadError.value = campaign.value ? '' : '搬迁活动不存在'
  } catch (e) {
    // 刷新瞬时失败时保留已加载活动,避免页面被清空成空白;首次加载失败 campaign 保持 null 由模板展示错误。
    loadError.value = (e as Error)?.message || '加载搬迁活动失败'
    if (notify) notifyError(e, '加载搬迁活动失败')
  }
}

// ===== 仓库对 =====
const repoColumns = [
  { title: '源仓库', key: 'source', width: 240 },
  { title: '目标仓库', key: 'target', width: 220 },
  { title: '状态', key: 'state', width: 100 },
  { title: '目标可写', key: 'writable', width: 140 },
  { title: '一致性', key: 'parity', width: 130 },
  { title: '最近错误', key: 'last_error', width: 220 },
  { title: '操作', key: 'actions', width: 110 },
]

function targetDisplay(r: MigrationRepo) {
  return r.target_repo_key || `${r.target_owner}/${r.target_name}`
}

interface ParitySummary {
  label: string
  color: string
}
function paritySummary(repo: MigrationRepo): ParitySummary {
  if (!repo.parity) return { label: '未校验', color: 'default' }
  try {
    const rep = JSON.parse(repo.parity) as ParityReport
    if (rep.stale) return { label: '已过期', color: 'orange' }
    if (rep.passed) return { label: '通过', color: 'green' }
    const count = rep.blocking?.length || 0
    return { label: count ? `阻塞 ${count}` : '未通过', color: 'red' }
  } catch {
    return { label: '已生成', color: 'default' }
  }
}

async function loadRepos(notify = true) {
  if (!campaignId.value) return
  reposLoading.value = true
  try {
    const data = await migrationApi.repos(campaignId.value)
    repos.value = data.list || []
    if (!repos.value.some((r) => r.id === selectedRepoId.value)) {
      selectedRepoId.value = repos.value[0]?.id || 0
    }
  } catch (e) {
    if (notify) notifyError(e, '加载仓库对失败')
  } finally {
    reposLoading.value = false
  }
}

// ===== 一致性报告 + 豁免 =====
const paritySectionRef = ref<HTMLElement | null>(null)
const selectedRepoId = ref(0)
const parity = ref<ParityReport | null>(null)
const parityError = ref('')
const parityLoading = ref(false)
const waivers = ref<MigrationWaiver[]>([])
const waiversLoading = ref(false)
let parityRequestSeq = 0

const repoSelectOptions = computed(() =>
  repos.value.map((r) => ({
    label: `${r.source_repo_key} → ${targetDisplay(r)}`,
    value: r.id,
  })),
)

const checkColumns = [
  { title: '类别', key: 'category', width: 140 },
  { title: '检查项', dataIndex: 'key', key: 'key', width: 240 },
  { title: '状态', key: 'status', width: 90 },
  { title: '详情', key: 'detail' },
]
function checkRowKey(record: ParityCheck) {
  return `${record.category}::${record.key}`
}

const waiverColumns = [
  { title: '类别', dataIndex: 'category', key: 'category', width: 120 },
  { title: '检查项', dataIndex: 'key', key: 'key', width: 180 },
  { title: '原因', dataIndex: 'reason', key: 'reason' },
  { title: '登记人', dataIndex: 'waived_by', key: 'waived_by', width: 120 },
  { title: '登记时间', key: 'created', width: 170 },
  { title: '操作', key: 'actions', width: 80 },
]

function waiverRowKey(w: MigrationWaiver) {
  return `${w.category}:${w.key}`
}

async function loadParityAndWaivers(repoId: number, opts?: { quiet?: boolean }) {
  const seq = ++parityRequestSeq
  if (!repoId) {
    parity.value = null
    parityError.value = ''
    waivers.value = []
    parityLoading.value = false
    waiversLoading.value = false
    return
  }
  parityLoading.value = true
  waiversLoading.value = true
  parityError.value = ''
  const [pRes, wRes] = await Promise.allSettled([
    migrationApi.parity(repoId),
    migrationApi.waivers(repoId),
  ])
  if (seq !== parityRequestSeq) return
  if (pRes.status === 'fulfilled') {
    parity.value = pRes.value
  } else {
    parity.value = null
    const msg = (pRes.reason as Error)?.message || '加载一致性报告失败'
    parityError.value = msg.includes('no parity report recorded yet')
      ? '该仓库对尚未生成一致性报告（执行「校验」后生成）'
      : msg
  }
  if (wRes.status === 'fulfilled') {
    waivers.value = wRes.value.list || []
  } else {
    waivers.value = []
    if (!opts?.quiet) notifyError(wRes.reason, '加载豁免列表失败')
  }
  parityLoading.value = false
  waiversLoading.value = false
}

function onRepoSelect(value: number) {
  selectedRepoId.value = value
  void loadParityAndWaivers(value)
}

async function reloadParity() {
  if (!selectedRepoId.value) return
  await loadParityAndWaivers(selectedRepoId.value)
}

function selectRepoForParity(repoId: number) {
  selectedRepoId.value = repoId
  void loadParityAndWaivers(repoId)
  nextTick(() => paritySectionRef.value?.scrollIntoView({ behavior: 'smooth', block: 'start' }))
}

// ===== 执行记录 =====
const runColumns = [
  { title: 'ID', dataIndex: 'id', key: 'id', width: 70 },
  { title: '类型', key: 'kind', width: 110 },
  { title: '仓库', key: 'repo', width: 200 },
  { title: '触发', dataIndex: 'trigger', key: 'trigger', width: 80 },
  { title: '状态', key: 'status', width: 90 },
  { title: '摘要', key: 'summary', width: 220 },
  { title: '错误', key: 'error', width: 220 },
  { title: '耗时', key: 'duration', width: 90 },
  { title: '时间', key: 'created', width: 170 },
]

function repoLabel(repoId: number) {
  if (!repoId) return '活动级'
  const r = repos.value.find((item) => item.id === repoId)
  return r ? r.source_repo_key : `#${repoId}`
}

async function loadRuns(notify = true) {
  if (!campaignId.value) return
  runsLoading.value = true
  try {
    const data = await migrationApi.runs({ campaign_id: campaignId.value, limit: 50 })
    runs.value = data.list || []
  } catch (e) {
    if (notify) notifyError(e, '加载执行记录失败')
  } finally {
    runsLoading.value = false
  }
}

// ===== 刷新 =====
async function refreshAll() {
  await Promise.all([loadCampaign(true), loadRepos(true), loadRuns(true)])
  await loadParityAndWaivers(selectedRepoId.value)
}

async function manualRefresh() {
  refreshing.value = true
  try {
    await refreshAll()
  } finally {
    refreshing.value = false
  }
}

// ===== 阶段动作 =====
type ActionName = 'prepare' | 'verify' | 'cutover' | 'rollback'
const actionLoading = ref<ActionName | ''>('')
const hasActionLoading = computed(() => actionLoading.value !== '')

async function doPrepare() {
  if (!campaign.value || !canWrite.value) return
  actionLoading.value = 'prepare'
  try {
    const rep = await migrationApi.prepare(campaign.value.id)
    if (rep.passed) {
      notifySuccess(`准备完成：${rep.repos?.length || 0} 个仓库对全部通过`)
    } else {
      const failed = (rep.repos || [])
        .filter((r) => r.error)
        .map((r) => `${r.source_repo_key}: ${r.error}`)
      notifyWarning(`准备未通过${failed.length ? `：${failed.join('；')}` : ''}`)
    }
    await refreshAll()
  } catch (e) {
    notifyError(e, '准备失败')
  } finally {
    actionLoading.value = ''
  }
}

async function doVerify() {
  if (!campaign.value || !canWrite.value) return
  actionLoading.value = 'verify'
  try {
    const rep = await migrationApi.verify(campaign.value.id)
    if (rep.passed) {
      notifySuccess('一致性校验通过')
    } else {
      notifyWarning(`一致性校验未通过：${rep.blocking?.length || 0} 项阻塞`)
    }
    await refreshAll()
  } catch (e) {
    notifyError(e, '一致性校验失败')
  } finally {
    actionLoading.value = ''
  }
}

const cutoverOpen = ref(false)
function openCutover() {
  if (!canWrite.value) return
  cutoverOpen.value = true
}

function summarizeCutoverIssues(rep: CutoverReport): string[] {
  return (rep.repos || [])
    .filter((r) => r.error)
    .map((r) => `${r.source_repo_key}: ${r.error}`)
}

async function doCutover() {
  if (!campaign.value || !canWrite.value) return
  actionLoading.value = 'cutover'
  try {
    const rep = await migrationApi.cutover(campaign.value.id)
    cutoverOpen.value = false
    if (rep.completed) {
      notifySuccess('切换完成：源仓已冻结，目标仓已接管写入')
    } else {
      const issues = summarizeCutoverIssues(rep)
      notifyWarning(`切换未完全完成${issues.length ? `：${issues.join('；')}` : ''}`)
    }
    await refreshAll()
  } catch (e) {
    notifyError(e, '切换失败')
  } finally {
    actionLoading.value = ''
  }
}

const rollbackOpen = ref(false)
const rollbackReason = ref('')
function openRollback() {
  if (!canWrite.value) return
  rollbackReason.value = ''
  rollbackOpen.value = true
}

async function doRollback() {
  if (!campaign.value || !canWrite.value) return
  const reason = rollbackReason.value.trim()
  if (!reason) {
    notifyError('请填写回滚原因')
    return
  }
  actionLoading.value = 'rollback'
  try {
    const rep = await migrationApi.rollback(campaign.value.id, reason)
    rollbackOpen.value = false
    if (rep.success) notifySuccess('回滚成功')
    else notifySuccess('回滚请求已处理')
    await refreshAll()
  } catch (e) {
    notifyError(e, '回滚失败')
  } finally {
    actionLoading.value = ''
  }
}

// ===== 添加仓库对 =====
const addRepoOpen = ref(false)
const addRepoSubmitting = ref(false)
const repoOptions = ref<Repo[]>([])
const repoOptionsLoading = ref(false)
const addRepoForm = reactive({
  source_repo_key: '',
  target_owner: '',
  target_name: '',
})
// 记录自动回填值,切换源仓库时仅在目标字段仍为空或仍是上次自动值时更新,不覆盖用户手改内容。
const autoFilledTarget = reactive({ owner: '', name: '' })

const sourceRepoOptions = computed(() =>
  repoOptions.value
    .filter((r) => !campaign.value?.project_id || !r.project_id || r.project_id === campaign.value.project_id)
    .filter((r) => !r.platform || r.platform.toLowerCase() === 'gitlab')
    .map((r) => ({
      label: `${r.key}（${r.name || r.platform_repo || ''}）`,
      value: r.key,
    })),
)

function filterRepoOption(input: string, option: { label?: string }) {
  return String(option?.label || '').toLowerCase().includes(input.toLowerCase())
}

async function loadRepoOptions() {
  repoOptionsLoading.value = true
  try {
    const params: { page: number; page_size: number; project_id?: number } = { page: 1, page_size: 500 }
    if (campaign.value?.project_id) params.project_id = campaign.value.project_id
    const data = await repoApi.list(params)
    repoOptions.value = data.list || []
  } catch (e) {
    notifyError(e, '加载仓库列表失败')
  } finally {
    repoOptionsLoading.value = false
  }
}

async function openAddRepo() {
  addRepoForm.source_repo_key = ''
  addRepoForm.target_owner = ''
  addRepoForm.target_name = ''
  autoFilledTarget.owner = ''
  autoFilledTarget.name = ''
  addRepoOpen.value = true
  if (!repoOptions.value.length) await loadRepoOptions()
}

function onSourceRepoChange(key: string) {
  const repo = repoOptions.value.find((r) => r.key === key)
  if (!repo) return
  const nextName = repo.platform_repo || repo.name || ''
  const nextOwner = repo.platform_owner || ''
  if (!addRepoForm.target_name || addRepoForm.target_name === autoFilledTarget.name) {
    addRepoForm.target_name = nextName
    autoFilledTarget.name = nextName
  }
  if (!addRepoForm.target_owner || addRepoForm.target_owner === autoFilledTarget.owner) {
    addRepoForm.target_owner = nextOwner
    autoFilledTarget.owner = nextOwner
  }
}

async function submitAddRepo() {
  if (!campaign.value || !canWrite.value) return
  const sourceKey = addRepoForm.source_repo_key.trim()
  const owner = addRepoForm.target_owner.trim()
  const name = addRepoForm.target_name.trim()
  if (!sourceKey) {
    notifyError('请选择源仓库')
    return
  }
  if (!owner || !name) {
    notifyError('请填写目标 Owner 和目标仓库名')
    return
  }
  addRepoSubmitting.value = true
  try {
    const res = await migrationApi.addRepo({
      campaign_id: campaign.value.id,
      source_repo_key: sourceKey,
      target_owner: owner,
      target_name: name,
    })
    addRepoOpen.value = false
    notifySuccess(`仓库对已添加${res.target_repo_key ? `：${res.target_repo_key}` : ''}`)
    await refreshAll()
  } catch (e) {
    notifyError(e, '添加仓库对失败')
  } finally {
    addRepoSubmitting.value = false
  }
}

// ===== 豁免 =====
const waiverOpen = ref(false)
const waiverSubmitting = ref(false)
const waiverDeleting = ref('')
const waiverPick = ref<number | undefined>(undefined)
const waiverForm = reactive({
  category: '',
  key: '',
  reason: '',
})

const FORBIDDEN_WAIVER_CATEGORIES = ['mapping', 'iid', 'refs']
function isForbiddenCategory(category?: string) {
  return FORBIDDEN_WAIVER_CATEGORIES.includes((category || '').trim().toLowerCase())
}
const waiverForbidden = computed(() => isForbiddenCategory(waiverForm.category))
const waiverSubmitDisabled = computed(
  () =>
    !selectedRepoId.value ||
    !waiverForm.category.trim() ||
    !waiverForm.key.trim() ||
    !waiverForm.reason.trim() ||
    waiverForbidden.value,
)

const failedChecks = computed(() =>
  (parity.value?.checks || []).filter((c) => c.status === 'fail'),
)

const failedCheckOptions = computed(() =>
  failedChecks.value.map((c, idx) => {
    const detail = c.detail
      ? ` — ${c.detail.length > 60 ? `${c.detail.slice(0, 60)}…` : c.detail}`
      : ''
    return {
      label: `${c.category}/${c.key}${detail}${isForbiddenCategory(c.category) ? '（不可豁免）' : ''}`,
      value: idx,
      disabled: isForbiddenCategory(c.category),
    }
  }),
)

function openWaiverModal() {
  waiverPick.value = undefined
  waiverForm.category = ''
  waiverForm.key = ''
  waiverForm.reason = ''
  waiverOpen.value = true
}

function onWaiverPick(value?: number) {
  waiverPick.value = value
  if (value === undefined || value === null) return
  const check = failedChecks.value[value]
  if (!check) return
  waiverForm.category = check.category
  waiverForm.key = check.key
}

async function submitWaiver() {
  if (!selectedRepoId.value || !canWrite.value) return
  const category = waiverForm.category.trim()
  const key = waiverForm.key.trim()
  const reason = waiverForm.reason.trim()
  if (!category || !key || !reason) {
    notifyError('请填写 category、key 与豁免原因')
    return
  }
  if (isForbiddenCategory(category)) {
    notifyError('mapping / iid / refs 类检查项不可豁免')
    return
  }
  waiverSubmitting.value = true
  try {
    await migrationApi.waiverAdd({
      repo_id: selectedRepoId.value,
      category,
      key,
      reason,
    })
    waiverOpen.value = false
    notifySuccess('豁免已登记，重新执行校验后生效')
    await loadParityAndWaivers(selectedRepoId.value)
  } catch (e) {
    notifyError(e, '登记豁免失败')
  } finally {
    waiverSubmitting.value = false
  }
}

async function deleteWaiver(w: MigrationWaiver) {
  if (!selectedRepoId.value || !canWrite.value) return
  waiverDeleting.value = waiverRowKey(w)
  try {
    await migrationApi.waiverDelete({
      repo_id: selectedRepoId.value,
      category: w.category,
      key: w.key,
    })
    notifySuccess('豁免已撤销，重新执行校验后生效')
    await loadParityAndWaivers(selectedRepoId.value)
  } catch (e) {
    notifyError(e, '撤销豁免失败')
  } finally {
    waiverDeleting.value = ''
  }
}

// ===== 初始化 =====
onMounted(async () => {
  if (!projectStore.loaded) void projectStore.fetchProjects()
  loading.value = true
  try {
    await Promise.all([loadPlatforms(), loadCampaign(true)])
    if (campaign.value) {
      await Promise.all([loadRepos(true), loadRuns(true)])
      await loadParityAndWaivers(selectedRepoId.value)
    }
  } finally {
    loading.value = false
  }
})
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.migration-detail {
  padding: 20px;
}

.block {
  margin-top: 16px;
}

.loading-wrap {
  padding: 100px 0;
  text-align: center;
}

.error-actions {
  margin-top: 16px;
}

.content-card {
  padding: 0;
}

.card-header {
  gap: 12px;
  flex-wrap: wrap;
}

.card-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-weight: 600;
  color: $text-primary;
}

.count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 20px;
  height: 20px;
  padding: 0 6px;
  border-radius: 10px;
  background: $bg-canvas;
  border: 1px solid $border-light;
  color: $text-secondary;
  font-size: 12px;
  font-weight: 500;
}

.info-body {
  padding: 16px;
}

.policy-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 6px;
}

.policy-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
  font-size: 13px;
  color: $text-secondary;
  margin-bottom: 4px;
}

.policy-callback {
  font-size: 13px;
  color: $text-secondary;
  word-break: break-all;
}

.muted {
  color: $text-tertiary;
}

.small {
  font-size: 12px;
}

.target-key {
  word-break: break-all;
}

.error-text {
  color: $error;
  word-break: break-all;
}

.parity-body {
  padding: 16px;
}

.parity-alert {
  margin-bottom: 12px;
}

.parity-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}

.parity-lines {
  margin-bottom: 12px;
  padding: 10px 12px;
  border-radius: $radius-md;
  font-size: 13px;

  .lines-title {
    font-weight: 600;
    margin-bottom: 4px;
  }

  ul {
    margin: 0;
    padding-left: 18px;
    word-break: break-all;
  }

  &.blocking {
    background: #fff2f0;
    border: 1px solid #ffccc7;
    color: $error;
  }

  &.warnings {
    background: #fff7e6;
    border: 1px solid #ffd591;
    color: #ad6800;
  }

  &.unsupported {
    background: #e6f7ff;
    border: 1px solid #91d5ff;
    color: #0958d9;
  }
}

.waiver-section {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid $border-muted;

  .section-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 8px;
  }

  .section-title {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    color: $text-primary;
  }
}

.hint {
  margin-top: 4px;
  font-size: 12px;
  color: $text-tertiary;
}

.confirm-list {
  margin: 14px 0 0;
  padding-left: 20px;
  color: $text-secondary;
  font-size: 13px;
  line-height: 1.8;
}

.rollback-form,
.modal-alert {
  margin-top: 14px;
}
</style>
