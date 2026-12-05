import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { useLocalStorage } from '@vueuse/core'
import { projectApi, type Project } from '@/api/projects'

/**
 * 全局项目上下文。
 *
 * currentId=0 表示"全部项目"（列表不过滤）。选择结果持久化，
 * 切换后任务/仓库列表按项目过滤；创建资源时默认落到当前项目。
 */
export const useProjectStore = defineStore('project', () => {
  const projects = ref<Project[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const currentId = useLocalStorage<number>('git-ferry-project-id', 0)

  const current = computed(() => projects.value.find((p) => p.id === currentId.value))
  const currentName = computed(() => current.value?.name || (currentId.value ? `#${currentId.value}` : '全部项目'))

  async function fetchProjects() {
    if (loading.value) return
    loading.value = true
    try {
      const data = await projectApi.list()
      projects.value = data.list || []
      loaded.value = true
      // 当前项目被归档/删除后回落到"全部项目"。
      if (currentId.value && !projects.value.some((p) => p.id === currentId.value)) {
        currentId.value = 0
      }
    } finally {
      loading.value = false
    }
  }

  function select(id: number) {
    currentId.value = id
  }

  return { projects, loading, loaded, currentId, current, currentName, fetchProjects, select }
})