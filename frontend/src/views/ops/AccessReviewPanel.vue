<template>
  <div class="access-review-panel">
    <a-card size="small" class="ar-card">
      <template #title>
        <span>访问复核</span>
        <a-typography-text type="secondary" class="card-hint">
          用户 × 全局角色 × 项目角色 × 活跃 API Key；季度复核 / 离职排查用
        </a-typography-text>
      </template>

      <a-space wrap class="ar-toolbar">
        <a-button type="primary" :loading="loading" @click="load">生成报告</a-button>
        <span class="dim">用户上限</span>
        <a-select v-model:value="limit" style="width: 110px" @change="load">
          <a-select-option :value="100">100</a-select-option>
          <a-select-option :value="500">500</a-select-option>
          <a-select-option :value="1000">1000</a-select-option>
          <a-select-option :value="2000">2000</a-select-option>
        </a-select>
        <span v-if="report" class="dim">生成于 {{ formatTime(report.generated_at) }}</span>
      </a-space>

      <a-alert
        v-if="report?.truncated"
        type="warning"
        show-icon
        class="ar-alert"
        :message="`用户总数 ${report.total_users}，本次仅复核前 ${report.users.length} 个；请缩小范围或调整上限`"
      />

      <template v-if="report">
        <a-row :gutter="[12, 12]" class="ar-stats">
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="用户" :value="report.summary.users" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="活跃用户" :value="report.summary.active_users" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="全局管理员" :value="report.summary.global_admins" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="项目" :value="report.summary.projects" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="项目授权" :value="report.summary.project_grants" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="活跃 API Key" :value="report.summary.active_api_keys" />
          </a-col>
          <a-col :xs="12" :sm="8" :md="6" :lg="3">
            <a-statistic title="无项目角色 readonly" :value="report.summary.users_without_explicit_role" />
          </a-col>
        </a-row>

        <a-card size="small" class="ar-sub" title="用户访问面">
          <a-table
            :data-source="report.users"
            :columns="userColumns"
            :loading="loading"
            row-key="id"
            size="small"
            :pagination="{ pageSize: 10, showSizeChanger: true }"
            :scroll="{ x: 980 }"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'status'">
                <a-tag :color="record.status === 'active' ? 'green' : 'default'">
                  {{ record.status || '—' }}
                </a-tag>
              </template>
              <template v-else-if="column.key === 'global_role'">
                <a-tag :color="roleColor(record.global_role)">{{ record.global_role || '—' }}</a-tag>
              </template>
              <template v-else-if="column.key === 'projects'">
                <a-space v-if="projectRoles(record).length" wrap :size="4">
                  <a-tag v-for="p in projectRoles(record)" :key="p.id" :color="roleColor(p.role)">
                    {{ p.key }}:{{ p.role }}
                  </a-tag>
                </a-space>
                <span v-else class="dim">—</span>
              </template>
              <template v-else-if="column.key === 'keys'">
                <a-tag v-if="record.active_api_keys > 0" color="blue">{{ record.active_api_keys }}</a-tag>
                <span v-else class="dim">0</span>
              </template>
              <template v-else-if="column.key === 'last_login'">
                <span class="dim">{{ formatTime(record.last_login_at) || '从未登录' }}</span>
              </template>
              <template v-else-if="column.key === 'source'">
                <span class="mono dim">{{ record.source || '—' }}</span>
              </template>
            </template>
          </a-table>
        </a-card>

        <a-row :gutter="[12, 12]">
          <a-col :xs="24" :lg="10">
            <a-card size="small" class="ar-sub" title="项目">
              <a-table
                :data-source="report.projects"
                :columns="projectColumns"
                row-key="id"
                size="small"
                :pagination="{ pageSize: 8, hideOnSinglePage: true }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'status'">
                    <a-tag :color="record.status === 'active' ? 'green' : 'orange'">
                      {{ record.status }}
                    </a-tag>
                  </template>
                  <template v-else-if="column.key === 'grants'">
                    <span class="dim">{{ grantCount(record.id) }}</span>
                  </template>
                </template>
              </a-table>
            </a-card>
          </a-col>
          <a-col :xs="24" :lg="14">
            <a-card size="small" class="ar-sub" title="授权清单">
              <a-table
                :data-source="report.grants"
                :columns="grantColumns"
                row-key="id"
                size="small"
                :pagination="{ pageSize: 8, showSizeChanger: true }"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'project'">
                    <span class="mono">{{ projectLabel(record.project_id) }}</span>
                  </template>
                  <template v-else-if="column.key === 'role'">
                    <a-tag :color="roleColor(record.role)">{{ record.role }}</a-tag>
                  </template>
                  <template v-else-if="column.key === 'subject'">
                    <span class="mono">{{ record.subject_type }}#{{ record.subject_id }}</span>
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
import { opsApi, type AccessReviewReport, type AccessReviewUser } from '@/api/ops'
import { formatTime } from '@/utils'

defineOptions({ name: 'AccessReviewPanel' })

const loading = ref(false)
const limit = ref(500)
const report = ref<AccessReviewReport | null>(null)

const userColumns = [
  { title: 'ID', dataIndex: 'id', key: 'id', width: 66 },
  { title: '用户名', dataIndex: 'username', key: 'username', width: 150 },
  { title: '显示名', dataIndex: 'display_name', key: 'display_name', width: 140 },
  { title: '状态', key: 'status', width: 90 },
  { title: '来源', key: 'source', width: 110 },
  { title: '全局角色', key: 'global_role', width: 110 },
  { title: '项目角色', key: 'projects' },
  { title: 'Active Keys', key: 'keys', width: 110 },
  { title: '最后登录', key: 'last_login', width: 170 },
]

const projectColumns = [
  { title: 'ID', dataIndex: 'id', key: 'id', width: 62 },
  { title: 'Key', dataIndex: 'key', key: 'key' },
  { title: '名称', dataIndex: 'name', key: 'name' },
  { title: '状态', key: 'status', width: 90 },
  { title: '授权数', key: 'grants', width: 84 },
]

const grantColumns = [
  { title: '项目', key: 'project', width: 160 },
  { title: '主体', key: 'subject', width: 150 },
  { title: '角色', key: 'role', width: 110 },
]

const projectKeyByID = computed(() => {
  const out: Record<number, string> = {}
  for (const p of report.value?.projects ?? []) out[p.id] = p.key
  return out
})

const grantCountByProject = computed(() => {
  const out: Record<number, number> = {}
  for (const g of report.value?.grants ?? []) out[g.project_id] = (out[g.project_id] ?? 0) + 1
  return out
})

function projectLabel(id: number): string {
  return projectKeyByID.value[id] ?? `#${id}`
}

function grantCount(id: number): number {
  return grantCountByProject.value[id] ?? 0
}

function projectRoles(user: AccessReviewUser): Array<{ id: number; key: string; role: string }> {
  return Object.entries(user.projects ?? {})
    .map(([id, role]) => ({ id: Number(id), key: projectLabel(Number(id)), role }))
    .sort((a, b) => a.key.localeCompare(b.key))
}

function roleColor(role?: string): string {
  if (role === 'admin') return 'red'
  if (role === 'operator') return 'blue'
  if (role === 'readonly') return 'default'
  return 'default'
}

async function load() {
  loading.value = true
  try {
    report.value = await opsApi.accessReview(limit.value)
  } catch (e) {
    message.error((e as Error).message || '访问复核失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.ar-toolbar {
  margin-bottom: 12px;
}

.ar-alert {
  margin-bottom: 12px;
}

.ar-stats {
  margin-bottom: 12px;
}

.ar-sub {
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