<template>
  <div class="audit-stats-panel">
    <a-card size="small" class="as-card">
      <template #title>
        <span>安全审计</span>
        <a-typography-text type="secondary" class="card-hint">
          拒绝 / 失败 / 登录失败 / CSRF 拒绝的时间窗聚合；按 action、资源、actor、项目下钻
        </a-typography-text>
      </template>

      <a-space wrap class="as-toolbar">
        <a-button type="primary" :loading="loading" @click="load">刷新统计</a-button>
        <span class="dim">时间窗</span>
        <a-select v-model:value="days" style="width: 110px" @change="load">
          <a-select-option :value="7">7 天</a-select-option>
          <a-select-option :value="30">30 天</a-select-option>
          <a-select-option :value="90">90 天</a-select-option>
          <a-select-option :value="365">365 天</a-select-option>
        </a-select>
        <a-input
          v-model:value="actor"
          placeholder="actor（可空）"
          allow-clear
          style="width: 220px"
          @press-enter="load"
        />
        <a-button :disabled="!report?.summary.denied" :loading="exporting" @click="exportDenied">
          导出拒绝 CSV
        </a-button>
        <span v-if="report" class="dim">
          扫描 {{ report.scanned }} / {{ report.total }} 条 · 自 {{ report.since }}
        </span>
      </a-space>

      <a-alert
        v-if="report?.truncated"
        type="warning"
        show-icon
        class="as-alert"
        :message="`日志总量 ${report.total}，本次仅聚合前 ${report.scanned} 条；请缩小时间窗或指定 actor`"
      />

      <template v-if="report">
        <a-row :gutter="[12, 12]" class="as-stats">
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="审计总数" :value="report.summary.total" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="鉴权拒绝" :value="report.summary.denied" :value-style="{ color: report.summary.denied ? '#cf222e' : undefined }" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="安全事件" :value="report.summary.security_events" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="失败操作" :value="report.summary.failed" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="登录失败" :value="report.summary.login_failures" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="CSRF 拒绝" :value="report.summary.csrf_denied" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="涉及 actor" :value="report.summary.distinct_actors" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="拒绝主体数" :value="report.summary.distinct_deniers" />
          </a-col>
        </a-row>

        <a-row :gutter="[12, 12]">
          <a-col :xs="24" :lg="8">
            <a-card size="small" class="as-sub" title="按动作">
              <a-table
                :data-source="report.by_action"
                :columns="countColumns"
                row-key="key"
                size="small"
                :pagination="{ pageSize: 10, hideOnSinglePage: true }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'key'">
                    <a-tag :color="record.key === 'authz.deny' ? 'red' : record.key === 'auth.login' ? 'blue' : 'default'">
                      {{ record.key }}
                    </a-tag>
                  </template>
                </template>
              </a-table>
            </a-card>
          </a-col>
          <a-col :xs="24" :lg="8">
            <a-card size="small" class="as-sub" title="按资源">
              <a-table
                :data-source="report.by_resource"
                :columns="countColumns"
                row-key="key"
                size="small"
                :pagination="{ pageSize: 10, hideOnSinglePage: true }"
              />
            </a-card>
          </a-col>
          <a-col :xs="24" :lg="8">
            <a-card size="small" class="as-sub" title="拒绝按项目">
              <a-table
                :data-source="report.denied_by_project"
                :columns="projectCountColumns"
                row-key="key"
                size="small"
                :pagination="{ pageSize: 10, hideOnSinglePage: true }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'key'">
                    <span class="mono">{{ projectLabel(record.key) }}</span>
                  </template>
                </template>
              </a-table>
            </a-card>
          </a-col>
        </a-row>

        <a-row :gutter="[12, 12]">
          <a-col :xs="24" :lg="12">
            <a-card size="small" class="as-sub" title="拒绝主体 Top">
              <a-table
                :data-source="report.denied_by_actor"
                :columns="countColumns"
                row-key="key"
                size="small"
                :pagination="{ pageSize: 10, hideOnSinglePage: true }"
              />
            </a-card>
          </a-col>
          <a-col :xs="24" :lg="12">
            <a-card size="small" class="as-sub" title="每日拒绝">
              <a-table
                :data-source="report.daily_denials"
                :columns="dailyColumns"
                row-key="date"
                size="small"
                :pagination="{ pageSize: 10, hideOnSinglePage: true }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'count'">
                    <a-progress
                      :percent="dailyPercent(record.count)"
                      :show-info="false"
                      size="small"
                      :stroke-color="record.count > 0 ? '#cf222e' : '#d0d7de'"
                    />
                    <span class="mono dim">{{ record.count }}</span>
                  </template>
                </template>
              </a-table>
            </a-card>
          </a-col>
        </a-row>
      </template>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { message } from 'ant-design-vue'
import { opsApi, type AuditStatsReport } from '@/api/ops'

defineOptions({ name: 'AuditStatsPanel' })

const loading = ref(false)
const exporting = ref(false)
const days = ref(30)
const actor = ref('')
const report = ref<AuditStatsReport | null>(null)

const countColumns = [
  { title: 'Key', dataIndex: 'key', key: 'key' },
  { title: '次数', dataIndex: 'count', key: 'count', width: 80 },
]
const projectCountColumns = [
  { title: '项目', key: 'key' },
  { title: '次数', dataIndex: 'count', key: 'count', width: 80 },
]
const dailyColumns = [
  { title: '日期', dataIndex: 'date', key: 'date', width: 120 },
  { title: '次数', key: 'count' },
]

const maxDaily = computed(() => {
  let max = 1
  for (const d of report.value?.daily_denials ?? []) max = Math.max(max, d.count)
  return max
})

function dailyPercent(count: number): number {
  return Math.round((count / maxDaily.value) * 100)
}

function projectLabel(id: string): string {
  return `project#${id}`
}

async function load() {
  loading.value = true
  try {
    report.value = await opsApi.auditStats({ days: days.value, actor: actor.value.trim() || undefined })
  } catch (e) {
    message.error((e as Error).message || '审计统计失败')
  } finally {
    loading.value = false
  }
}

async function exportDenied() {
  exporting.value = true
  try {
    const blob = await opsApi.exportAuditCSV('authz.deny')
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `audit-deny-${new Date().toISOString().slice(0, 10)}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    message.error((e as Error).message || '导出失败')
  } finally {
    exporting.value = false
  }
}

onMounted(load)
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.as-toolbar {
  margin-bottom: 12px;
}

.as-alert {
  margin-bottom: 12px;
}

.as-stats {
  margin-bottom: 12px;
}

.as-sub {
  margin-top: 12px;
  background: transparent;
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