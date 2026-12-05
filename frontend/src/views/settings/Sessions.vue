<template>
  <a-card title="我的会话" :bordered="false">
    <a-table :columns="columns" :data-source="sessions" :loading="loading" row-key="id" size="middle" :pagination="false">
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'current'">
          <a-tag v-if="record.current" color="blue">当前会话</a-tag>
        </template>
        <template v-else-if="column.key === 'created'">{{ formatTime(record.created_at) }}</template>
        <template v-else-if="column.key === 'seen'">{{ formatTime(record.last_seen_at) }}</template>
        <template v-else-if="column.key === 'expires'">{{ formatTime(record.expires_at) }}</template>
        <template v-else-if="column.key === 'action'">
          <a-button v-if="!record.current && !record.revoked_at" danger size="small" @click="revoke(record.id)">
            吊销
          </a-button>
        </template>
      </template>
    </a-table>
  </a-card>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { message } from 'ant-design-vue'
import * as authApi from '@/api/auth'
import type { SessionItem } from '@/api/auth'

const columns = [
  { title: '状态', key: 'current', width: 110 },
  { title: 'IP', dataIndex: 'ip', key: 'ip', width: 140 },
  { title: 'User-Agent', dataIndex: 'user_agent', key: 'ua', ellipsis: true },
  { title: '创建', key: 'created', width: 180 },
  { title: '最后活跃', key: 'seen', width: 180 },
  { title: '过期', key: 'expires', width: 180 },
  { title: '操作', key: 'action', width: 90 },
]
const sessions = ref<SessionItem[]>([])
const loading = ref(false)

function formatTime(v: string) {
  return new Date(v).toLocaleString()
}

async function load() {
  loading.value = true
  try {
    sessions.value = (await authApi.listSessions()).list
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}

async function revoke(id: number) {
  try {
    await authApi.revokeSession(id)
    message.success('已吊销')
    await load()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '吊销失败')
  }
}

onMounted(load)
</script>