<script setup lang="ts">
import { computed, ref } from 'vue'
import { login, register, type CurrentUser } from './api/auth'

const emit = defineEmits<{ 'signed-in': [user: CurrentUser] }>()
const mode = ref<'login' | 'register'>('login')
const username = ref('')
const name = ref('')
const password = ref('')
const isSubmitting = ref(false)
const error = ref('')

const messages = {
  login: {
    title: 'Вход',
    submit: 'Войти',
    pending: 'Входим…',
    switchMode: 'Создать аккаунт',
    failure: 'Не удалось войти. Попробуйте ещё раз.',
  },
  register: {
    title: 'Регистрация',
    submit: 'Зарегистрироваться',
    pending: 'Создаём аккаунт…',
    switchMode: 'Вернуться ко входу',
    failure: 'Не удалось зарегистрироваться. Попробуйте ещё раз.',
  },
}
const text = computed(() => messages[mode.value])

const authErrors = {
  'invalid-credentials': 'Неверное имя пользователя или пароль',
  'invalid-registration': 'Проверьте имя пользователя, имя и пароль.',
  'username-taken': 'Это имя пользователя уже занято.',
  'rate-limited': 'Слишком много попыток. Попробуйте позже.',
}

async function submit() {
  if (isSubmitting.value) {
    return
  }

  isSubmitting.value = true
  error.value = ''

  try {
    const result =
      mode.value === 'register'
        ? await register({ username: username.value, name: name.value, password: password.value })
        : await login(username.value, password.value)
    if (result.status === 'signed-in') {
      password.value = ''
      emit('signed-in', result.user)
    } else {
      error.value = authErrors[result.status]
    }
  } catch {
    error.value = text.value.failure
  } finally {
    isSubmitting.value = false
  }
}

function toggleMode() {
  mode.value = mode.value === 'login' ? 'register' : 'login'
  password.value = ''
  error.value = ''
}
</script>

<template>
  <section aria-labelledby="auth-title">
    <h2 id="auth-title">{{ text.title }}</h2>
    <form @submit.prevent="submit">
      <div>
        <label for="auth-username">Имя пользователя</label>
        <input
          id="auth-username"
          v-model="username"
          name="username"
          autocomplete="username"
          :aria-describedby="mode === 'register' ? 'username-hint' : undefined"
          required
        />
        <small v-if="mode === 'register'" id="username-hint">
          От 3 до 32 символов. Латинские буквы, цифры и подчёркивание.
        </small>
      </div>
      <div v-if="mode === 'register'">
        <label for="auth-name">Отображаемое имя</label>
        <input id="auth-name" v-model="name" name="name" autocomplete="name" required />
      </div>
      <div>
        <label for="auth-password">Пароль</label>
        <input
          id="auth-password"
          v-model="password"
          name="password"
          type="password"
          :autocomplete="mode === 'register' ? 'new-password' : 'current-password'"
          :aria-describedby="mode === 'register' ? 'password-hint' : undefined"
          required
        />
        <small v-if="mode === 'register'" id="password-hint">От 15 до 128 символов.</small>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <button type="submit" :disabled="isSubmitting">
        {{ isSubmitting ? text.pending : text.submit }}
      </button>
    </form>
    <button type="button" :disabled="isSubmitting" @click="toggleMode">{{ text.switchMode }}</button>
  </section>
</template>
