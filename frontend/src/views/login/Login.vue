<template>
  <div class="login-container">
    <div class="login-card">
      <div class="login-header">
        <div class="logo-icon">
          <svg width="36" height="36" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="10"/>
            <path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/>
          </svg>
        </div>
        <h1>GitFerry</h1>
        <p>代码摆渡 · 同步 · 发布 · 备份</p>
      </div>

      <a-tabs v-model:activeKey="tab" centered class="login-tabs">
        <a-tab-pane key="account" tab="账号登录">
          <a-form :model="accountForm" name="accountLogin" @finish="handleAccountLogin">
            <a-form-item name="username" :rules="[{ required: true, message: '请输入用户名' }]">
              <a-input v-model:value="accountForm.username" placeholder="用户名" size="large" autofocus>
                <template #prefix><UserOutlined style="color: #bfbfbf" /></template>
              </a-input>
            </a-form-item>
            <a-form-item name="password" :rules="[{ required: true, message: '请输入密码' }]">
              <a-input-password v-model:value="accountForm.password" placeholder="密码" size="large">
                <template #prefix><LockOutlined style="color: #bfbfbf" /></template>
              </a-input-password>
            </a-form-item>
            <a-form-item>
              <a-button type="primary" html-type="submit" size="large" block :loading="loading">
                登录
              </a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>

        <a-tab-pane key="apikey" tab="API Key">
          <a-form :model="keyForm" name="keyLogin" @finish="handleKeyLogin">
            <a-form-item name="apiKey" :rules="[{ required: true, message: '请输入 API Key' }]">
              <a-input-password v-model:value="keyForm.apiKey" placeholder="请输入 API Key" size="large">
                <template #prefix><LockOutlined style="color: #bfbfbf" /></template>
              </a-input-password>
            </a-form-item>
            <a-form-item>
              <a-button type="primary" html-type="submit" size="large" block :loading="loading">
                登录
              </a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>
      </a-tabs>

      <div class="login-footer">
        <div class="footer-tip">
          <InfoCircleOutlined />
          <span v-if="tab === 'account'">首次登录请使用管理员提供的账号</span>
          <span v-else>兼容模式：仅建议脚本或临时使用，建议迁移到账号登录</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { LockOutlined, InfoCircleOutlined, UserOutlined } from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { notifySuccess, notifyError } from '@/utils/notify'

const router = useRouter()
const authStore = useAuthStore()
const loading = ref(false)
const tab = ref<'account' | 'apikey'>('account')

const accountForm = reactive({ username: '', password: '' })
const keyForm = reactive({ apiKey: '' })

const handleAccountLogin = async () => {
  loading.value = true
  try {
    await authStore.login(accountForm.username.trim(), accountForm.password)
    notifySuccess('登录成功')
    if (authStore.mustChangePassword) {
      await router.push('/settings/password')
    } else {
      await router.push('/dashboard')
    }
  } catch (e) {
    notifyError(e instanceof Error ? e.message : '登录失败，请检查账号密码')
  } finally {
    loading.value = false
  }
}

const handleKeyLogin = async () => {
  loading.value = true
  try {
    await authStore.loginWithKey(keyForm.apiKey.trim())
    notifySuccess('登录成功')
    await router.push('/dashboard')
  } catch (e) {
    notifyError(e instanceof Error ? e.message : 'API Key 无效或已过期')
  } finally {
    loading.value = false
  }
}
</script>

<style scoped lang="scss">
@use '@/styles/variables.scss' as *;

.login-container {
  min-height: 100vh;
  display: flex;
  justify-content: center;
  align-items: center;
  background:
    radial-gradient(1200px 500px at 50% -20%, #dbeafe 0%, transparent 60%),
    $bg-canvas;
  padding: 24px;
}

.login-card {
  width: 400px;
  max-width: 100%;
  padding: 36px 32px;
  background: $bg-primary;
  border: 1px solid $border-light;
  border-radius: $radius-xl;
  box-shadow: 0 12px 40px rgba(31, 35, 40, 0.08);
}

.login-header {
  text-align: center;
  margin-bottom: 16px;

  .logo-icon {
    margin-bottom: 12px;
    color: $primary;
    display: flex;
    justify-content: center;
  }

  h1 {
    font-size: 22px;
    color: $text-primary;
    margin: 0 0 6px 0;
    font-weight: 700;
    letter-spacing: -0.4px;
  }

  p {
    font-size: $fs-body;
    color: $text-secondary;
    margin: 0;
  }
}

.login-tabs {
  :deep(.ant-input-affix-wrapper),
  :deep(.ant-btn) {
    border-radius: $radius-md;
  }

  :deep(.ant-btn) {
    height: 36px;
    font-size: $fs-md;
    font-weight: 500;
  }
}

.login-footer {
  text-align: center;
  margin-top: 8px;

  .footer-tip {
    font-size: $fs-body;
    color: $text-secondary;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }
}
</style>