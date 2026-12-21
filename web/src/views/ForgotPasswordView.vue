<script setup lang="ts">
import { ref } from 'vue'
import { RouterLink } from 'vue-router'
import { auth } from '../api/auth'
import FormFeedback from '../components/FormFeedback.vue'
import { useForm } from '../composables/useForm'

const email = ref('')
const message = ref('')
const { pending, error, remaining, submit, coolDown } = useForm()
function requestReset() {
  return submit(async () => {
    message.value = ''
    message.value = (await auth.requestPasswordReset(email.value)).message
    coolDown(60)
  })
}
</script>

<template>
  <div class="card">
    <h2>找回密码</h2>
    <p class="subtitle">输入账号已验证的主邮箱，打开邮件中的链接即可设置新密码。</p>
    <form @submit.prevent="requestReset" :aria-busy="pending">
      <label for="reset-email">邮箱</label>
      <input
        id="reset-email"
        v-model="email"
        type="email"
        maxlength="254"
        autocomplete="email"
        required
      />
      <FormFeedback :error="error" :success="message" />
      <button class="primary" :disabled="pending || remaining > 0">
        {{ pending ? '正在申请…' : remaining > 0 ? remaining + ' 秒后可重新发送' : '发送重置邮件' }}
      </button>
    </form>
    <p class="form-footer"><RouterLink to="/auth/login">返回登录</RouterLink></p>
  </div>
</template>
