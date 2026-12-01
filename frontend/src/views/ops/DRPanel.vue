<template>
  <div>
    <a-space class="toolbar" wrap>
      <a-button type="primary" :loading="drilling" @click="runBatchDrill">批量灾备演练</a-button>
      <a-button @click="buildManifest">生成完整性清单</a-button>
      <a-button @click="verifyManifest">校验完整性</a-button>
      <a-button @click="loadRpo">刷新 RPO</a-button>
      <a-button :loading="driftLoading" @click="runDrift">漂移检测</a-button>
      <a-button @click="verifyAuditChain">审计链校验</a-button>
      <a-button @click="exportReport('json')">导出 JSON</a-button>
      <a-button @click="exportReport('csv')">导出 CSV</a-button>
      <a-button type="primary" @click="showCreateSchedule = true">新建演练计划</a-button>
    </a-space>

    <!-- 演练计划创建(#64:taskKey 空=全局;cron 经后端校验) -->
    <a-modal v-model:open="showCreateSchedule" title="新建演练计划" @ok="createSchedule" :confirm-loading="scheduleCreating">
      <a-form layout="vertical">
        <a-form-item label="范围任务 key(留空 = 全局,演练备份目录全部 bundle)">
          <a-input v-model:value="scheduleForm.taskKey" placeholder="留空 = 全局" />
        </a-form-item>
        <a-form-item label="cron 表达式" required>
          <a-input v-model:value="scheduleForm.cron" placeholder="0 3 * * *" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 恢复就绪度(#55:六指标一次取回,core DRDashboard 契约) -->
    <a-divider style="margin: 12px 0">恢复就绪度</a-divider>
    <a-row :gutter="12">
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="最近成功备份" :value="dash?.last_successful_backup?.slice(0, 16)?.replace('T', ' ') || '—'"
            :value-style="{ fontSize: '15px' }" />
        </a-card>
      </a-col>
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="RPO(最差)" :value="dash?.rpo?.overall_rpo_human || '—'"
            :value-style="{ fontSize: '15px', color: (dash?.rpo?.violations ?? 0) > 0 ? '#cf1322' : '#3f8600' }" />
        </a-card>
      </a-col>
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="实测 RTO" :value="dash?.restore_verification?.measured_rto_human || '未演练'"
            :value-style="{ fontSize: '15px' }" />
          <div v-if="!dash?.restore_verification?.measured_rto_human" class="muted">无成功演练,不做推断</div>
        </a-card>
      </a-col>
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="备份完整性" :value="dash?.restore_verification?.chain_valid ? '链完整' : '待校验'"
            :value-style="{ fontSize: '15px', color: dash?.restore_verification?.chain_valid ? '#3f8600' : '#d46b08' }" />
        </a-card>
      </a-col>
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="恢复验证" :value="rvText"
            :value-style="{ fontSize: '15px', color: dash?.restore_verification?.last_success ? '#3f8600' : '#cf1322' }" />
        </a-card>
      </a-col>
      <a-col :span="4">
        <a-card size="small">
          <a-statistic title="保护覆盖率" :value="(dash?.protection_coverage?.percent ?? 0).toFixed(0) + '%'"
            :value-style="{ fontSize: '15px', color: pcColor }" />
          <div class="muted">{{ dash?.protection_coverage?.enabled_tasks ?? 0 }}/{{ dash?.protection_coverage?.total_tasks ?? 0 }} 启用冷备</div>
        </a-card>
      </a-col>
    </a-row>

    <!-- 可操作项前置(#55:三类状态不折叠进报告) -->
    <a-alert v-if="unprotectedTasks.length" type="warning" show-icon style="margin-top: 12px"
      :message="`未开启冷备的任务(${unprotectedTasks.length}):${unprotectedTasks.join('、')} —— 可在任务列表开启 git_bundle`" />
    <a-alert v-if="dash && !dash.restore_verification.last_success && dash.restore_verification.has_drill"
      type="error" show-icon style="margin-top: 8px"
      message="最近一次演练失败 —— 恢复验证未通过,请检查演练报告与告警链路" />
    <a-alert v-if="drillFailSchedule" type="warning" show-icon style="margin-top: 8px"
      :message="`演练计划异常:${drillFailSchedule}`" />

    <!-- 演练计划 -->
    <a-table v-if="dash?.schedules?.length" :data-source="dash.schedules" :columns="scheduleColumns"
      row-key="task_key" size="middle" style="margin-top: 12px" :pagination="false">
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'status'">
          <a-tag :color="record.lastStatus === 'success' ? 'green' : record.lastStatus === 'failed' ? 'red' : 'default'">
            {{ record.lastStatus || '待首轮' }}
          </a-tag>
        </template>
        <template v-else-if="column.key === 'scope'">{{ record.taskKey || '全局(全部 bundle)' }}</template>
        <template v-else-if="column.key === 'next'">
          {{ record.nextFireAt?.replace('T', ' ').slice(0, 19) || '—' }}
        </template>
        <template v-else-if="column.key === 'op'">
          <a-space>
            <a-button size="small" @click="toggleSchedule(record.taskKey, !record.enabled)">
              {{ record.enabled ? '停用' : '启用' }}
            </a-button>
            <a-button size="small" danger @click="removeSchedule(record.taskKey)">删除</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-row :gutter="16" style="margin-top: 16px">
      <a-col :span="8">
        <a-card size="small" title="RPO / RTO">
          <a-statistic title="最差 RPO" :value="rpo?.overall_rpo_human || '-'" />
          <a-statistic title="超标任务" :value="rpo?.violations ?? 0" style="margin-top: 12px" />
          <a-statistic title="最差任务" :value="rpo?.worst_task || '-'" style="margin-top: 12px" />
        </a-card>
      </a-col>
      <a-col :span="8">
        <a-card size="small" title="备份完整性">
          <p v-if="manifestResult">
            <a-tag :color="manifestResult.ok ? 'green' : 'red'">
              {{ manifestResult.ok ? '通过' : '失败' }}
            </a-tag>
            {{ manifestResult.message }}
          </p>
          <p v-else-if="manifest">
            Merkle Root: <code>{{ manifest.merkle_root?.slice(0, 16) }}…</code>
            <br />条目 {{ manifest.entry_count }} ·
            {{ formatSize(manifest.total_size) }}
          </p>
          <p v-else>尚未生成清单</p>
        </a-card>
      </a-col>
      <a-col :span="8">
        <a-card size="small" title="审计哈希链">
          <p v-if="auditChain">
            <a-tag :color="auditChain.ok ? 'green' : 'red'">
              {{ auditChain.ok ? '完整' : '已破坏' }}
            </a-tag>
            已校验 {{ auditChain.checked }} 条
            <span v-if="!auditChain.ok">· {{ auditChain.message }}</span>
          </p>
          <p v-else>点击右上角校验</p>
        </a-card>
      </a-col>
    </a-row>

    <a-divider>RPO 明细</a-divider>
    <a-table
      :data-source="rpo?.metrics || []"
      :columns="rpoColumns"
      row-key="task_key"
      size="middle"
      :pagination="{ pageSize: 10 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'rpo'">
          <a-tag :color="record.rpo_violated ? 'red' : 'green'">{{ record.rpo_human }}</a-tag>
        </template>
        <template v-else-if="column.key === 'size'">{{ formatSize(record.total_size) }}</template>
      </template>
    </a-table>

    <a-divider>漂移检测</a-divider>
    <a-alert
      v-if="drift"
      :type="drift.drifted > 0 ? 'warning' : 'success'"
      show-icon
      style="margin-bottom: 12px"
      :message="`已检查 ${drift.checked} 个任务，漂移 ${drift.drifted} 个`"
    />
    <a-table
      v-if="drift && drift.items?.length"
      :data-source="drift.items"
      :columns="driftColumns"
      row-key="task_key"
      size="middle"
      :pagination="{ pageSize: 8 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'status'">
          <a-tag :color="record.drifted ? 'red' : 'green'">{{ record.message }}</a-tag>
        </template>
      </template>
    </a-table>

    <a-divider>演练历史</a-divider>
    <a-table
      :data-source="history"
      :columns="drillColumns"
      row-key="hash"
      size="middle"
      :pagination="{ pageSize: 8 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'status'">
          <a-tag :color="record.report?.success ? 'green' : 'red'">
            {{ record.report?.success ? '成功' : '失败' }}
          </a-tag>
        </template>
        <template v-else-if="column.key === 'rto'">{{ record.report?.est_rto }}</template>
        <template v-else-if="column.key === 'bundle'">{{ record.report?.bundle_name }}</template>
        <template v-else-if="column.key === 'time'">
          {{ record.report?.started_at?.replace('T', ' ').slice(0, 19) }}
        </template>
      </template>
    </a-table>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  opsApi,
  type BackupManifest,
  type DrillHistoryEntry,
  type DriftReport,
  type DRDashboard,
  type ManifestVerifyResult,
  type RPOReport,
} from '@/api/ops'
import { notifyError, notifySuccess } from '@/utils/notify'

defineOptions({ name: 'DRPanel' })

// ===== 恢复就绪度(#55) =====
const dash = ref<DRDashboard | null>(null)
const scheduleLoading = ref(false)

const rvText = computed(() => {
  const rv = dash.value?.restore_verification
  if (!rv?.has_drill) return '未演练'
  return rv.last_success ? `通过(${rv.measured_rto_human || '—'})` : '失败'
})
const pcColor = computed(() => {
  const p = dash.value?.protection_coverage?.percent ?? 0
  return p >= 80 ? '#3f8600' : p >= 50 ? '#d46b08' : '#cf1322'
})
const unprotectedTasks = computed(() => {
  // 保护覆盖缺口:总任务里未启用冷备的(从 RPO 明细对不出启用集时以覆盖数提示)
  const total = dash.value?.protection_coverage?.total_tasks ?? 0
  const enabled = dash.value?.protection_coverage?.enabled_tasks ?? 0
  return total - enabled > 0 ? [`${total - enabled} 个任务未启用 git_bundle`] : []
})
const drillFailSchedule = computed(() => {
  const bad = dash.value?.schedules?.filter((x) => x.last_status === 'failed') || []
  return bad.length ? `${bad.length} 个计划最近演练失败(见下表 last_error)` : ''
})

const scheduleColumns = [
  { title: '范围', key: 'scope' },
  { title: 'cron', dataIndex: 'cron' },
  { title: '最近结果', key: 'status' },
  { title: '下次演练', key: 'next' },
  { title: '', key: 'op', width: 80 },
]

async function loadDashboard() {
  try {
    dash.value = await opsApi.drDashboard()
  } catch (e) {
    notifyError(e, '加载恢复就绪度失败')
  }
}

const showCreateSchedule = ref(false)
const scheduleCreating = ref(false)
const scheduleForm = ref({ taskKey: '', cron: '' })

async function createSchedule() {
  scheduleCreating.value = true
  try {
    await opsApi.upsertDrillSchedule(scheduleForm.value.taskKey.trim(), scheduleForm.value.cron.trim())
    notifySuccess('演练计划已创建')
    showCreateSchedule.value = false
    scheduleForm.value = { taskKey: '', cron: '' }
    await loadDashboard()
  } catch (e) {
    notifyError(e, '创建演练计划失败')
  } finally {
    scheduleCreating.value = false
  }
}

async function toggleSchedule(taskKey: string, enabled: boolean) {
  try {
    await opsApi.setDrillScheduleEnabled(taskKey, enabled)
    notifySuccess(enabled ? '已启用' : '已停用')
    await loadDashboard()
  } catch (e) {
    notifyError(e, '启停失败')
  }
}

async function removeSchedule(taskKey: string) {
  scheduleLoading.value = true
  try {
    await opsApi.deleteDrillSchedule(taskKey)
    notifySuccess('演练计划已删除')
    await loadDashboard()
  } catch (e) {
    notifyError(e, '删除演练计划失败')
  } finally {
    scheduleLoading.value = false
  }
}

const drilling = ref(false)
const driftLoading = ref(false)
const rpo = ref<RPOReport | null>(null)
const manifest = ref<BackupManifest | null>(null)
const manifestResult = ref<ManifestVerifyResult | null>(null)
const history = ref<DrillHistoryEntry[]>([])
const auditChain = ref<{ ok: boolean; checked: number; message?: string } | null>(null)
const drift = ref<DriftReport | null>(null)

const rpoColumns = [
  { title: '任务', dataIndex: 'task_key', ellipsis: true },
  { title: '最近备份', dataIndex: 'last_backup_at', width: 180 },
  { title: 'RPO', key: 'rpo', width: 100 },
  { title: '估算 RTO', dataIndex: 'est_rto', width: 100 },
  { title: '份数', dataIndex: 'bundle_count', width: 80 },
  { title: '总大小', key: 'size', width: 100 },
]

const drillColumns = [
  { title: '状态', key: 'status', width: 80 },
  { title: 'Bundle', key: 'bundle', ellipsis: true },
  { title: 'RTO', key: 'rto', width: 100 },
  { title: '时间', key: 'time', width: 170 },
]

const driftColumns = [
  { title: '任务', dataIndex: 'task_key', ellipsis: true },
  { title: '分支', dataIndex: 'branch', width: 120 },
  { title: '状态', key: 'status', width: 160 },
  { title: '本地领先', dataIndex: 'local_ahead', width: 90 },
  { title: '远端领先', dataIndex: 'remote_ahead', width: 90 },
]

function formatSize(n: number) {
  if (n > 1 << 20) return (n / (1 << 20)).toFixed(1) + ' MB'
  if (n > 1 << 10) return (n / (1 << 10)).toFixed(1) + ' KB'
  return (n || 0) + ' B'
}

async function runBatchDrill() {
  drilling.value = true
  try {
    const d = await opsApi.runDRDrill(undefined, true, 3)
    notifySuccess(`演练完成: ${d.summary?.success ?? 0}/${d.summary?.total ?? 0} 成功`)
    await loadHistory()
    await loadRpo()
  } catch (e) {
    notifyError(e, '灾备演练失败')
  } finally {
    drilling.value = false
  }
}

async function buildManifest() {
  try {
    manifest.value = await opsApi.buildBackupManifest()
    manifestResult.value = null
    notifySuccess('清单已生成')
  } catch (e) {
    notifyError(e, '生成清单失败')
  }
}

async function verifyManifest() {
  try {
    manifestResult.value = await opsApi.verifyBackupManifest()
    if (manifestResult.value?.ok) notifySuccess('完整性校验通过')
  } catch (e) {
    notifyError(e, '完整性校验失败')
  }
}

async function loadRpo() {
  try {
    rpo.value = await opsApi.rpoReport()
  } catch (e) {
    notifyError(e, '加载 RPO 失败')
  }
}

async function loadHistory() {
  try {
    const d = await opsApi.drillHistory(20)
    history.value = d.items || []
  } catch (e) {
    notifyError(e, '加载演练历史失败')
  }
}

async function verifyAuditChain() {
  try {
    auditChain.value = await opsApi.verifyAuditChain()
  } catch (e) {
    notifyError(e, '审计链校验失败')
  }
}

async function runDrift() {
  driftLoading.value = true
  try {
    drift.value = await opsApi.detectDrift()
    if ((drift.value?.drifted ?? 0) > 0) {
      notifyError(new Error(`${drift.value.drifted} drifted`), `检测到 ${drift.value.drifted} 个任务漂移`)
    } else {
      notifySuccess(`全部 ${drift.value?.checked ?? 0} 个任务一致`)
    }
  } catch (e) {
    notifyError(e, '漂移检测失败')
  } finally {
    driftLoading.value = false
  }
}

async function exportReport(format: 'json' | 'csv') {
  try {
    const blob = await opsApi.exportDrillHistory(format)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `dr-drill-report.${format}`
    a.click()
    URL.revokeObjectURL(url)
    notifySuccess(`已导出 ${format.toUpperCase()}`)
  } catch (e) {
    notifyError(e, '导出演练报告失败')
  }
}

onMounted(() => {
  loadDashboard()
  loadRpo()
  loadHistory()
})
</script>

<style scoped>
.toolbar {
  margin-bottom: 8px;
}
.muted {
  font-size: 12px;
  color: rgba(0, 0, 0, 0.45);
}
</style>
