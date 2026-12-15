<script setup lang="ts">
import { ref } from 'vue'
import { login } from './api/auth'

const username = ref('')
const password = ref('')
const signedInUsername = ref<string | null>(null)
const isSubmitting = ref(false)
const error = ref('')

const loginErrors = {
  'invalid-credentials': 'Неверное имя пользователя или пароль',
  'rate-limited': 'Слишком много попыток. Попробуйте позже.',
}

async function submit() {
  if (isSubmitting.value) {
    return
  }

  isSubmitting.value = true
  error.value = ''

  try {
    const result = await login(username.value, password.value)
    if (result.status === 'signed-in') {
      signedInUsername.value = result.username
      password.value = ''
    } else {
      error.value = loginErrors[result.status]
    }
  } catch {
    error.value = 'Не удалось войти. Попробуйте ещё раз.'
  } finally {
    isSubmitting.value = false
  }
}
</script>

<template>
  <section aria-labelledby="login-title">
    <h2 id="login-title">Вход</h2>
    <form v-if="signedInUsername === null" @submit.prevent="submit">
      <div>
        <label for="login-username">Имя пользователя</label>
        <input
          id="login-username"
          v-model="username"
          name="username"
          autocomplete="username"
          required
        />
      </div>
      <div>
        <label for="login-password">Пароль</label>
        <input
          id="login-password"
          v-model="password"
          name="password"
          type="password"
          autocomplete="current-password"
          required
        />
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <button type="submit" :disabled="isSubmitting">
        {{ isSubmitting ? 'Входим…' : 'Войти' }}
      </button>
    </form>
    <p v-else role="status">Вы вошли как {{ signedInUsername }}</p>
  </section>
</template>
