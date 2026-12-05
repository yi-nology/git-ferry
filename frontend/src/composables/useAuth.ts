import { computed } from 'vue'
import { useAuthStore } from '@/stores/auth'

export function useAuth() {
  const store = useAuthStore()
  return {
    user: computed(() => store.user),
    isAdmin: computed(() => store.isAdmin),
    canWrite: computed(() => store.canWrite),
    mustChangePassword: computed(() => store.mustChangePassword),
  }
}