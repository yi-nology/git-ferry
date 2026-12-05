<template>
  <a-card title="修改密码" :bordered="false" class="password-card">
    <a-alert
      v-if="auth.mustChangePassword.value"
      type="warning"
      show-icon
      message="首次登录或密码已被重置，请先修改密码后继续使用。"
      class="force-tip"
    />
    <a-form layout="vertical" :model="form" @finish="submit">
      <a-form-item label="当前密码" required>
        <a-input-password v-model:value="form.current" autocomplete="current-password" />
      </a-form-item>
      <a-form-item label="新密码" required>
        <a-input-password v-model:value="form.next" autocomplete="new-password" placeholder="至少 12 个字符" />
      </a-form-item>
      <a-form-item label="确认新密码" required>
        <a-input-password v-model:value="form.confirm" autocomplete="new-password" />
      </a-form-item>
      <a-form-item>
        <a-button type="primary" html-type="submit" :loading="loading">保存</a-button>
        <a-button v-if="!auth.mustChangePassword.value" class="cancel" @click="router.back()">取消</a-button>
      </a-form-item>
    </a-form>
  </a-card>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import * as authApi from '@/api/auth'
import { useAuth } from '@/composables/useAuth'
import { useAuthStore } from '@/stores/auth'

const router = useRouter()
const auth = useAuth()
const store = useAuthStore()
const loading = ref(false)
const form = reactive({ current: '', next: '', confirm: '' })

async function submit() {
  if (form.next.length < 12) {
    message.warning('新密码至少 12 个字符')
    return
  }
  if (form.next !== form.confirm) {
    message.warning('两次输入的新密码不一致')
    return
  }
  loading.value = true
  try {
    await authApi.changePassword(form.current, form.next)
    await store.fetchMe()
    message.success('密码已更新')
    await router.push('/dashboard')
  } catch (e) {
    message.error(e instanceof Error ? e.message : '修改失败')
  } finally {
    loading.value = false
  }
}
</script>

<style scoped lang="scss">
.password-card {
  max-width: 520px;
}
.force-tip {
  margin-bottom: 16px;
}
.cancel {
  margin-left: 8px;
}
</style>