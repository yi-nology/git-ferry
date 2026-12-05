<template>
  <div class="page-container">
    <PageHeader title="项目与授权" subtitle="以项目为资源边界，按项目授予角色">
      <template #actions>
        <a-button v-if="auth.isAdmin" type="primary" @click="openProjectCreate">
          <template #icon><PlusOutlined /></template>
          新建项目
        </a-button>
      </template>
    </PageHeader>

    <a-tabs v-model:activeKey="activeTab">
      <a-tab-pane key="projects" tab="项目">
        <div class="content-card">
          <a-table
            :data-source="projects"
            :columns="projectColumns"
            :loading="loading"
            :pagination="false"
            row-key="id"
            :custom-row="projectRow"
            :row-class-name="projectRowClass"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'status'">
                <a-tag :color="record.status === 'active' ? 'green' : 'default'">
                  {{ record.status === 'active' ? '使用中' : '已归档' }}
                </a-tag>
              </template>
              <template v-else-if="column.key === 'myRole'">
                <a-tag v-if="auth.isAdmin" color="blue">全局管理员</a-tag>
                <a-tag v-else-if="auth.projectRole(record.id)" :color="roleColor(auth.projectRole(record.id))">
                  {{ auth.projectRole(record.id) }}
                </a-tag>
                <span v-else class="muted">—</span>
              </template>
              <template v-else-if="column.key === 'actions'">
                <a-button type="link" size="small" @click.stop="selectProject(record)">授权</a-button>
                <a-button
                  v-if="auth.isAdmin && record.id !== 1"
                  type="link"
                  size="small"
                  @click.stop="toggleArchive(record)"
                >
                  {{ record.status === 'active' ? '归档' : '恢复' }}
                </a-button>
              </template>
            </template>
          </a-table>
        </div>

        <div v-if="selectedProject" class="content-card grant-card">
          <div class="grant-head">
            <div>
              <div class="grant-title">项目授权 · {{ selectedProject.name }}</div>
              <div class="muted">用户直授与用户组授权取最高角色；全局管理员不受项目限制。</div>
            </div>
            <a-space v-if="auth.canManageProject(selectedProject.id)">
              <a-button size="small" @click="openMove">搬迁资源</a-button>
              <a-button type="primary" size="small" @click="openGrantCreate">
                <template #icon><PlusOutlined /></template>
                添加授权
              </a-button>
            </a-space>
          </div>
          <a-table
            :data-source="grants"
            :columns="grantColumns"
            :loading="grantLoading"
            :pagination="false"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'subject'">
                <a-tag :color="record.subject_type === 'group' ? 'purple' : 'cyan'">
                  {{ record.subject_type === 'group' ? '用户组' : '用户' }}
                </a-tag>
                <span>{{ subjectLabel(record) }}</span>
              </template>
              <template v-else-if="column.key === 'role'">
                <a-tag :color="roleColor(record.role)">{{ record.role }}</a-tag>
              </template>
              <template v-else-if="column.key === 'actions'">
                <a-popconfirm
                  v-if="auth.canManageProject(selectedProject.id)"
                  title="撤销这个授权？"
                  ok-text="撤销"
                  cancel-text="取消"
                  @confirm="removeGrant(record)"
                >
                  <a-button type="link" size="small" danger>撤销</a-button>
                </a-popconfirm>
              </template>
            </template>
          </a-table>
        </div>
      </a-tab-pane>

      <a-tab-pane key="groups" tab="用户组">
        <div class="content-card">
          <div class="grant-head">
            <div class="muted">用户组作为授权主体：组内成员继承组的项目角色。</div>
            <a-button v-if="auth.isAdmin" type="primary" size="small" @click="openGroupCreate">
              <template #icon><PlusOutlined /></template>
              新建用户组
            </a-button>
          </div>
          <a-table
            :data-source="groups"
            :columns="groupColumns"
            :loading="loading"
            :pagination="false"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'actions'">
                <a-button type="link" size="small" @click="openMembers(record)">成员</a-button>
                <a-popconfirm
                  v-if="auth.isAdmin"
                  title="删除用户组？组授权会一并移除。"
                  ok-text="删除"
                  cancel-text="取消"
                  @confirm="removeGroup(record)"
                >
                  <a-button type="link" size="small" danger>删除</a-button>
                </a-popconfirm>
              </template>
            </template>
          </a-table>
        </div>
      </a-tab-pane>
    </a-tabs>

    <!-- 新建项目 -->
    <a-modal v-model:open="projectModal" title="新建项目" @ok="createProject" ok-text="创建" cancel-text="取消">
      <a-form layout="vertical">
        <a-form-item label="项目 Key" required>
          <a-input v-model:value="projectForm.key" placeholder="team-a（小写字母/数字/连字符）" />
        </a-form-item>
        <a-form-item label="名称">
          <a-input v-model:value="projectForm.name" placeholder="Team A" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model:value="projectForm.description" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 添加授权 -->
    <a-modal v-model:open="grantModal" title="添加项目授权" @ok="createGrant" ok-text="授权" cancel-text="取消">
      <a-form layout="vertical">
        <a-form-item label="主体类型" required>
          <a-radio-group v-model:value="grantForm.subject_type">
            <a-radio-button value="user">用户</a-radio-button>
            <a-radio-button value="group">用户组</a-radio-button>
          </a-radio-group>
        </a-form-item>
        <a-form-item v-if="grantForm.subject_type === 'user'" label="用户" required>
          <a-select
            v-model:value="grantForm.subject_id"
            show-search
            :filter-option="false"
            placeholder="输入用户名/显示名搜索"
            style="width: 100%"
            @search="loadDirectory"
          >
            <a-select-option v-for="u in directoryUsers" :key="u.id" :value="u.id">
              {{ u.display_name || u.username }}（{{ u.username }}）
            </a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item v-else label="用户组" required>
          <a-select v-model:value="grantForm.subject_id" placeholder="选择用户组" style="width: 100%">
            <a-select-option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="角色" required>
          <a-select v-model:value="grantForm.role" style="width: 100%">
            <a-select-option value="admin">admin — 可写 + 可管理项目授权</a-select-option>
            <a-select-option value="operator">operator — 可写</a-select-option>
            <a-select-option value="readonly">readonly — 只读</a-select-option>
          </a-select>
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 资源搬迁 -->
    <a-modal v-model:open="moveModal" title="搬迁资源" @ok="moveResource" ok-text="搬迁" cancel-text="取消">
      <a-form layout="vertical">
        <a-form-item label="源项目">
          <a-input :value="selectedProject?.name" disabled />
        </a-form-item>
        <a-form-item label="资源类型" required>
          <a-select v-model:value="moveForm.resource_type" style="width: 100%">
            <a-select-option value="task">同步任务（key）</a-select-option>
            <a-select-option value="repo">仓库（key）</a-select-option>
            <a-select-option value="mirror_channel">镜像通道（数字 ID）</a-select-option>
            <a-select-option value="history_channel">历史通道（数字 ID）</a-select-option>
            <a-select-option value="webhook_rule">Webhook 规则（数字 ID）</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="资源标识" required>
          <a-input v-model:value="moveForm.identifier" placeholder="task/repo 填 key；通道/规则填数字 ID" />
        </a-form-item>
        <a-form-item label="目标项目" required>
          <a-select v-model:value="moveForm.target_project_id" placeholder="选择目标项目" style="width: 100%">
            <a-select-option
              v-for="p in projects.filter((x) => x.id !== selectedProject?.id && x.status === 'active')"
              :key="p.id"
              :value="p.id"
            >
              {{ p.name }}
            </a-select-option>
          </a-select>
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 新建用户组 -->
    <a-modal v-model:open="groupModal" title="新建用户组" @ok="createGroup" ok-text="创建" cancel-text="取消">
      <a-form layout="vertical">
        <a-form-item label="组 Key" required>
          <a-input v-model:value="groupForm.key" placeholder="team-a-devs" />
        </a-form-item>
        <a-form-item label="名称">
          <a-input v-model:value="groupForm.name" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 组成员 -->
    <a-modal v-model:open="memberModal" :title="`成员 · ${memberGroup?.name || ''}`" :footer="null">
      <div class="member-add">
        <a-input-number v-model:value="memberUserId" :min="1" placeholder="用户 ID" style="width: 160px" />
        <a-button type="primary" :disabled="!memberUserId" @click="addMember">添加成员</a-button>
      </div>
      <a-table :data-source="members" :columns="memberColumns" :pagination="false" row-key="id" size="small">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'actions'">
            <a-button type="link" size="small" danger @click="removeMember(record)">移除</a-button>
          </template>
        </template>
      </a-table>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import PageHeader from '@/components/common/PageHeader.vue'
import { useAuthStore } from '@/stores/auth'
import { useProjectStore } from '@/stores/project'
import {
  directoryApi,
  groupApi,
  projectApi,
  type DirectoryUser,
  type Grant,
  type Group,
  type GroupMemberUser,
  type Project,
} from '@/api/projects'
import { notifyError, notifySuccess, notifyWarning } from '@/utils/notify'

defineOptions({ name: 'ProjectSettings' })

const auth = useAuthStore()
const projectStore = useProjectStore()

const activeTab = ref('projects')
const loading = ref(false)
const projects = ref<Project[]>([])
const groups = ref<Group[]>([])
const selectedProject = ref<Project | null>(null)
const grants = ref<Grant[]>([])
const grantLoading = ref(false)

const projectColumns = [
  { title: '项目', key: 'name', dataIndex: 'name' },
  { title: 'Key', key: 'key', dataIndex: 'key', width: 160 },
  { title: '状态', key: 'status', width: 100 },
  { title: '我的角色', key: 'myRole', width: 140 },
  { title: '操作', key: 'actions', width: 160 },
]

const grantColumns = [
  { title: '主体', key: 'subject' },
  { title: '角色', key: 'role', width: 120 },
  { title: '操作', key: 'actions', width: 100 },
]

const groupColumns = [
  { title: '用户组', key: 'name', dataIndex: 'name' },
  { title: 'Key', key: 'key', dataIndex: 'key', width: 180 },
  { title: '描述', key: 'description', dataIndex: 'description' },
  { title: '操作', key: 'actions', width: 160 },
]

const memberColumns = [
  { title: '用户', key: 'name', dataIndex: 'display_name' },
  { title: '用户名', key: 'username', dataIndex: 'username' },
  { title: '操作', key: 'actions', width: 80 },
]

const roleColor = (role?: string) => (role === 'admin' ? 'blue' : role === 'operator' ? 'green' : 'default')

function projectRow(record: Project) {
  return { onClick: () => selectProject(record) }
}

function projectRowClass(record: Project) {
  return selectedProject.value?.id === record.id ? 'project-row--active' : ''
}

function subjectLabel(record: Grant) {
  if (record.subject_type === 'group') {
    return groups.value.find((g) => g.id === record.subject_id)?.name || `用户组 #${record.subject_id}`
  }
  const u = directoryUsers.value.find((x) => x.id === record.subject_id)
  return u ? `${u.display_name || u.username}（${u.username}）` : `用户 #${record.subject_id}`
}

async function load() {
  loading.value = true
  try {
    const [p, g] = await Promise.all([projectApi.list(), groupApi.list()])
    projects.value = p.list || []
    groups.value = g.list || []
    // 授权表要显示用户/组名称，而不是裸 ID。
    void loadDirectory()
    if (selectedProject.value) {
      selectedProject.value = projects.value.find((x) => x.id === selectedProject.value?.id) || null
    }
    // 顶栏项目切换器同步最新列表
    await projectStore.fetchProjects()
  } catch (e) {
    notifyError(e, '加载项目失败')
  } finally {
    loading.value = false
  }
}

async function selectProject(p: Project) {
  selectedProject.value = p
  grantLoading.value = true
  try {
    const data = await projectApi.grants(p.id)
    grants.value = data.list || []
  } catch (e) {
    grants.value = []
    notifyError(e, '加载授权失败')
  } finally {
    grantLoading.value = false
  }
}

// --- 新建项目 ---
const projectModal = ref(false)
const projectForm = reactive({ key: '', name: '', description: '' })

function openProjectCreate() {
  Object.assign(projectForm, { key: '', name: '', description: '' })
  projectModal.value = true
}

async function createProject() {
  if (!projectForm.key) {
    notifyWarning('请填写项目 Key')
    return
  }
  try {
    await projectApi.create({ ...projectForm })
    notifySuccess('项目已创建')
    projectModal.value = false
    await load()
  } catch (e) {
    notifyError(e, '创建项目失败')
  }
}

async function toggleArchive(p: Project) {
  try {
    await projectApi.update(p.id, { status: p.status === 'active' ? 'archived' : 'active' })
    notifySuccess('项目状态已更新')
    await load()
  } catch (e) {
    notifyError(e, '更新项目失败')
  }
}

// --- 授权 ---
const grantModal = ref(false)
const grantForm = reactive<{ subject_type: 'user' | 'group'; subject_id: number | undefined; role: string }>({
  subject_type: 'user',
  subject_id: undefined,
  role: 'operator',
})
const directoryUsers = ref<DirectoryUser[]>([])

async function loadDirectory(search = '') {
  try {
    const data = await directoryApi.users(search || undefined)
    directoryUsers.value = data.list || []
  } catch (e) {
    notifyError(e, '加载用户目录失败')
  }
}

function openGrantCreate() {
  Object.assign(grantForm, { subject_type: 'user', subject_id: undefined, role: 'operator' })
  grantModal.value = true
  void loadDirectory()
}

async function createGrant() {
  if (!selectedProject.value) return
  if (!grantForm.subject_id) {
    notifyWarning('请选择授权主体')
    return
  }
  try {
    await projectApi.setGrant(selectedProject.value.id, {
      subject_type: grantForm.subject_type,
      subject_id: grantForm.subject_id,
      role: grantForm.role,
    })
    notifySuccess('授权已保存')
    grantModal.value = false
    await selectProject(selectedProject.value)
  } catch (e) {
    notifyError(e, '保存授权失败')
  }
}

async function removeGrant(record: Grant) {
  if (!selectedProject.value) return
  try {
    await projectApi.deleteGrant(selectedProject.value.id, record.id)
    notifySuccess('授权已撤销')
    await selectProject(selectedProject.value)
  } catch (e) {
    notifyError(e, '撤销授权失败')
  }
}

// --- 资源搬迁 ---
const moveModal = ref(false)
const moveForm = reactive<{ resource_type: string; identifier: string; target_project_id: number | undefined }>({
  resource_type: 'task',
  identifier: '',
  target_project_id: undefined,
})

function openMove() {
  Object.assign(moveForm, { resource_type: 'task', identifier: '', target_project_id: undefined })
  moveModal.value = true
}

async function moveResource() {
  if (!selectedProject.value) return
  if (!moveForm.identifier || !moveForm.target_project_id) {
    notifyWarning('请填写资源标识并选择目标项目')
    return
  }
  try {
    await projectApi.moveResource(selectedProject.value.id, {
      resource_type: moveForm.resource_type,
      identifier: moveForm.identifier.trim(),
      target_project_id: moveForm.target_project_id,
    })
    notifySuccess('资源已搬迁')
    moveModal.value = false
    await load()
    await selectProject(selectedProject.value)
  } catch (e) {
    notifyError(e, '搬迁失败')
  }
}

// --- 用户组 ---
const groupModal = ref(false)
const groupForm = reactive({ key: '', name: '' })

function openGroupCreate() {
  Object.assign(groupForm, { key: '', name: '' })
  groupModal.value = true
}

async function createGroup() {
  if (!groupForm.key) {
    notifyWarning('请填写用户组 Key')
    return
  }
  try {
    await groupApi.create({ ...groupForm })
    notifySuccess('用户组已创建')
    groupModal.value = false
    await load()
  } catch (e) {
    notifyError(e, '创建用户组失败')
  }
}

async function removeGroup(record: Group) {
  try {
    await groupApi.remove(record.id)
    notifySuccess('用户组已删除')
    await load()
  } catch (e) {
    notifyError(e, '删除用户组失败')
  }
}

// --- 组成员 ---
const memberModal = ref(false)
const memberGroup = ref<Group | null>(null)
const members = ref<GroupMemberUser[]>([])
const memberUserId = ref<number | undefined>()

async function openMembers(g: Group) {
  memberGroup.value = g
  memberUserId.value = undefined
  memberModal.value = true
  await loadMembers()
}

async function loadMembers() {
  if (!memberGroup.value) return
  try {
    const data = await groupApi.members(memberGroup.value.id)
    members.value = data.list || []
  } catch (e) {
    notifyError(e, '加载成员失败')
  }
}

async function addMember() {
  if (!memberGroup.value || !memberUserId.value) return
  try {
    await groupApi.addMember(memberGroup.value.id, memberUserId.value)
    notifySuccess('成员已添加')
    memberUserId.value = undefined
    await loadMembers()
  } catch (e) {
    notifyError(e, '添加成员失败')
  }
}

async function removeMember(user: GroupMemberUser) {
  if (!memberGroup.value) return
  try {
    await groupApi.removeMember(memberGroup.value.id, user.id)
    notifySuccess('成员已移除')
    await loadMembers()
  } catch (e) {
    notifyError(e, '移除成员失败')
  }
}

const defaultProject = computed(() => projects.value.find((p) => p.id === 1))

onMounted(async () => {
  await load()
  if (defaultProject.value) await selectProject(defaultProject.value)
})
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.content-card {
  margin-bottom: 16px;
}

.grant-card {
  margin-top: 16px;
}

.grant-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.grant-title {
  font-weight: 600;
  margin-bottom: 4px;
}

.muted {
  color: $text-tertiary;
  font-size: 12px;
}

.member-add {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;
}

:deep(.project-row--active) {
  background: $primary-soft;
}

:deep(.ant-table-row) {
  cursor: pointer;
}
</style>