<script setup lang="ts">
import { ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { auth } from '../api/auth'
import FormFeedback from '../components/FormFeedback.vue'
import { useForm } from '../composables/useForm'
import { useEmailProof } from '../emailProof'

const { token, clearProof } = useEmailProof('/auth/reset-password')
const password = ref('')
const complete = ref(false)
const { pending, error, remaining, submit } = useForm()
watch(token, (value) => {
  if (value) {
    password.value = ''
    complete.value = false
    error.value = null
  }
})
function reset() {
  return submit(async () => {
    const submittedToken = token.value
    await auth.resetPassword(submittedToken, password.value)
    if (token.value !== submittedToken) return
    password.value = ''
    clearProof()
    complete.value = true
  })
}
</script>

<template>
  <div class="card">
    <h2>重置密码</h2>
    <FormFeedback
      :error="error"
      :success="complete ? '密码已重置，请使用新密码登录。' : undefined"
    />
    <form v-if="token" @submit.prevent="reset" :aria-busy="pending">
      <label for="new-password">新密码</label>
      <input
        id="new-password"
        v-model="password"
        type="password"
        minlength="12"
        autocomplete="new-password"
        required
      />
      <p class="hint">至少 12 个字符，最多 1024 字节。重置后，所有设备都需要重新登录。</p>
      <button class="primary" :disabled="pending || remaining > 0">
        {{ pending ? '正在重置…' : remaining > 0 ? remaining + ' 秒后重试' : '保存新密码' }}
      </button>
    </form>
    <p v-else-if="!complete" class="notice" role="status">链接缺少验证信息，请从邮件重新打开。</p>
    <p v-if="!complete"><RouterLink to="/auth/forgot-password">重新申请重置邮件</RouterLink></p>
    <p class="form-footer"><RouterLink to="/auth/login">返回登录</RouterLink></p>
  </div>
</template>
