<template>
  <div>
    <a-space class="toolbar" wrap>
      <a-button type="primary" @click="openCreate">新建策略层</a-button>
      <a-button :loading="loading" @click="loadAll">刷新</a-button>
      <a-divider type="vertical" />
      <a-input v-model:value="preview.taskKey" placeholder="试算任务 key(可空)" style="width: 200px" />
      <a-select v-model:value="preview.domain" style="width: 120px">
        <a-select-option value="sync">sync</a-select-option>
        <a-select-option value="publish">publish</a-select-option>
        <a-select-option value="restore">restore</a-select-option>
      </a-select>
      <a-input v-model:value="preview.action" placeholder="动作(如 run)" style="width: 140px" />
      <a-button :loading="previewLoading" @click="doPreview">评估试算</a-button>
    </a-space>

    <!-- 试算结果 -->
    <a-alert v-if="previewResult" :type="previewType" show-icon closable style="margin: 12px 0"
      :message="`试算 ${previewResult.decision.toUpperCase()} —— ${previewResult.reason}`"
      @close="previewResult = null" />

    <!-- 继承链三层视图 -->
    <a-table
      :data-source="scopes"
      :columns="scopeColumns"
      row-key="scope"
      size="middle"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'scope'">
          <a-tag :color="scopeColor(record.scope)">{{ scopeLabel(record.scope) }}</a-tag>
        </template>
        <template v-else-if="column.key === 'rules'">
          <a-tag v-for="(r, i) in parseRules(record.rulesJson)" :key="i" style="margin-bottom: 4px"
            :color="effectColor(r.effect)">
            {{ r.action }} → {{ r.effect }}<span v-if="r.reason" class="dim">({{ r.reason }})</span>
          </a-tag>
        </template>
        <template v-else-if="column.key === 'enabled'">
          <a-tag :color="record.enabled ? 'green' : 'default'">{{ record.enabled ? '生效' : '停用' }}</a-tag>
        </template>
        <template v-else-if="column.key === 'op'">
          <a-space>
            <a-button size="small" @click="openEdit(record)">编辑</a-button>
            <a-popconfirm title="删除该策略层(继承链回落上层)?" @confirm="removeScope(record.scope)">
              <a-button size="small" danger>删除</a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-divider>评估留痕(审计可回放:谁在何时以什么策略版本被拒/放行/需审批)</a-divider>
    <a-space wrap style="margin-bottom: 8px">
      <a-select v-model:value="evalFilter.domain" style="width: 120px" allowClear placeholder="域">
        <a-select-option value="sync">sync</a-select-option>
        <a-select-option value="publish">publish</a-select-option>
        <a-select-option value="restore">restore</a-select-option>
      </a-select>
      <a-select v-model:value="evalFilter.decision" style="width: 150px" allowClear placeholder="决策">
        <a-select-option value="allow">allow</a-select-option>
        <a-select-option value="deny">deny</a-select-option>
        <a-select-option value="require_approval">require_approval</a-select-option>
      </a-select>
      <a-button :loading="evalLoading" @click="loadEvaluations">查询留痕</a-button>
    </a-space>
    <a-table
      :data-source="evaluations"
      :columns="evalColumns"
      row-key="id"
      size="middle"
      :pagination="{ pageSize: 10 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'decision'">
          <a-tag :color="effectColor(record.decision)">{{ record.decision }}</a-tag>
        </template>
        <template v-else-if="column.key === 'object'">
          {{ record.taskKey || record.platformKey || '—' }}
        </template>
        <template v-else-if="column.key === 'time'">
          {{ record.createdAt?.replace('T', ' ').slice(0, 19) }}
        </template>
      </template>
    </a-table>

    <!-- 创建/编辑层 -->
    <a-modal v-model:open="editOpen" :title="editOriginal ? `编辑策略层 ${editOriginal}` : '新建策略层'"
      @ok="saveScope" :confirm-loading="saving">
      <a-form layout="vertical">
        <a-form-item label="scope" required>
          <a-input v-model:value="form.scope" :disabled="!!editOriginal" placeholder="global / platform:github / task:my-key" />
        </a-form-item>
        <a-form-item label="规则(每行:动作|效果|理由可空)">
          <a-textarea v-model:value="rulesText" :rows="5" placeholder="run|deny|维护窗口&#10;publish|allow|发布白名单&#10;*|deny|默认全关" />
        </a-form-item>
        <a-typography-text type="secondary" class="hint">
          继承链:task &gt; platform &gt; global,层内 exact 优先于通配(*);首个命中即终。
        </a-typography-text>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { opsApi, type PolicyEvaluation, type PolicyScope } from '@/api/ops'
import { notifyError, notifySuccess } from '@/utils/notify'

defineOptions({ name: 'PolicyPanel' })

const loading = ref(false)
const saving = ref(false)
const scopes = ref<PolicyScope[]>([])
const evaluations = ref<PolicyEvaluation[]>([])
const evalLoading = ref(false)
const evalFilter = ref<{ domain?: string; decision?: string }>({})

const editOpen = ref(false)
const editOriginal = ref('')
const form = ref({ scope: '' })
const rulesText = ref('')

const preview = ref({ domain: 'sync', action: 'run', taskKey: '' })
const previewLoading = ref(false)
const previewResult = ref<{ decision: string; reason: string } | null>(null)
const previewType = ref<'success' | 'error' | 'warning'>('success')

const scopeColumns = [
  { title: '层', key: 'scope' },
  { title: '版本', dataIndex: 'version', width: 70 },
  { title: '规则', key: 'rules', ellipsis: true },
  { title: '状态', key: 'enabled', width: 80 },
  { title: '最近变更', dataIndex: 'updatedAt', width: 170 },
  { title: '', key: 'op', width: 150 },
]
const evalColumns = [
  { title: '域', dataIndex: 'domain', width: 80 },
  { title: '动作', dataIndex: 'action', width: 110 },
  { title: '对象', key: 'object', width: 180 },
  { title: '决策', key: 'decision', width: 130 },
  { title: '理由', dataIndex: 'reason', ellipsis: true },
  { title: '发起者', dataIndex: 'operator', width: 130 },
  { title: '时间', key: 'time', width: 170 },
]

function scopeLabel(scope: string) {
  if (scope === 'global') return '全局'
  if (scope.startsWith('platform:')) return '平台 ' + scope.slice(9)
  if (scope.startsWith('task:')) return '任务 ' + scope.slice(5)
  return scope
}
function scopeColor(scope: string) {
  if (scope === 'global') return 'blue'
  if (scope.startsWith('platform:')) return 'cyan'
  return 'purple'
}
function effectColor(effect: string) {
  switch (effect) {
    case 'allow':
    case 'succeeded':
      return 'green'
    case 'deny':
    case 'failed':
      return 'red'
    case 'require_approval':
      return 'orange'
    default:
      return 'default'
  }
}
function parseRules(json: string): { action: string; effect: string; reason?: string }[] {
  try {
    return JSON.parse(json || '[]')
  } catch {
    return []
  }
}

async function loadAll() {
  loading.value = true
  try {
    scopes.value = (await opsApi.listPolicyScopes()) || []
  } catch (e) {
    notifyError(e, '加载策略层失败')
  } finally {
    loading.value = false
  }
}

async function loadEvaluations() {
  evalLoading.value = true
  try {
    evaluations.value = (await opsApi.listPolicyEvaluations(evalFilter.value.domain || '', evalFilter.value.decision || '')) || []
  } catch (e) {
    notifyError(e, '加载评估留痕失败')
  } finally {
    evalLoading.value = false
  }
}

function openCreate() {
  editOriginal.value = ''
  form.value = { scope: '' }
  rulesText.value = ''
  editOpen.value = true
}

function openEdit(record: PolicyScope) {
  editOriginal.value = record.scope
  form.value = { scope: record.scope }
  rulesText.value = parseRules(record.rulesJson)
    .map((r) => [r.action, r.effect, r.reason || ''].join('|'))
    .join('\n')
  editOpen.value = true
}

async function saveScope() {
  const rules = rulesText.value
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((line) => {
      const [action, effect, ...rest] = line.split('|').map((x) => x.trim())
      return { action: action || '', effect: effect || '', reason: rest.join('|') || undefined }
    })
    .filter((r) => r.action && r.effect)
  if (!form.value.scope || rules.length === 0) {
    notifyError(new Error('missing'), 'scope 与至少一条规则必填')
    return
  }
  saving.value = true
  try {
    const res = await opsApi.upsertPolicyScope(form.value.scope, rules)
    notifySuccess(`策略已保存:${form.value.scope} → v${res.version}`)
    editOpen.value = false
    await loadAll()
  } catch (e) {
    notifyError(e, '保存策略失败')
  } finally {
    saving.value = false
  }
}

async function removeScope(scope: string) {
  try {
    await opsApi.deletePolicyScope(scope)
    notifySuccess('策略层已删除(继承链回落上层)')
    await loadAll()
  } catch (e) {
    notifyError(e, '删除策略层失败')
  }
}

async function doPreview() {
  previewLoading.value = true
  try {
    const res = await opsApi.previewPolicy(preview.value.domain, preview.value.action, preview.value.taskKey)
    previewResult.value = res
    previewType.value = res.decision === 'allow' ? 'success' : res.decision === 'deny' ? 'error' : 'warning'
  } catch (e) {
    notifyError(e, '试算失败')
  } finally {
    previewLoading.value = false
  }
}

onMounted(loadAll)
</script>

<style scoped>
.toolbar {
  margin-bottom: 8px;
}
.dim {
  opacity: 0.6;
}
.hint {
  font-size: 12px;
}
</style>
