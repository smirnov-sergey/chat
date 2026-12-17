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
  <section class="auth-card" aria-labelledby="auth-title">
    <h2 id="auth-title">{{ text.title }}</h2>
    <form :aria-busy="isSubmitting" @submit.prevent="submit">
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
      <p v-if="error" class="auth-error" role="alert">{{ error }}</p>
      <button type="submit" :disabled="isSubmitting">
        {{ isSubmitting ? text.pending : text.submit }}
      </button>
    </form>
    <button class="auth-switch" type="button" :disabled="isSubmitting" @click="toggleMode">
      {{ text.switchMode }}
    </button>
  </section>
</template>

<style scoped>
.auth-card {
  box-sizing: border-box;
  display: grid;
  gap: 1.25rem;
  width: min(100%, 26rem);
  padding: clamp(1.125rem, 4vw, 2rem);
  border: 1px solid #d6dfdb;
  border-radius: 1rem;
  background: #fff;
  box-shadow: 0 1rem 2.5rem #23332d12;
}

h2 {
  margin: 0;
  font-size: clamp(1.375rem, 4vw, 1.75rem);
  line-height: 1.2;
  letter-spacing: -0.03em;
}

form,
form > div {
  display: grid;
  min-width: 0;
}

form {
  gap: 1rem;
}

form > div {
  gap: 0.375rem;
}

label {
  font-size: 0.875rem;
  font-weight: 600;
}

input {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  min-height: 2.875rem;
  padding: 0.625rem 0.75rem;
  border: 1px solid #b9c9c0;
  border-radius: 0.625rem;
  background: #fafcfb;
  color: inherit;
}

small {
  color: #51665c;
  font-size: 0.8125rem;
}

button {
  min-height: 2.875rem;
  padding: 0.625rem 1rem;
  border: 1px solid #28664d;
  border-radius: 0.625rem;
  background: #28664d;
  color: #fff;
  cursor: pointer;
}

button[type='submit']:not(:disabled):hover {
  background: #23513d;
}

.auth-switch {
  border-color: #b9c9c0;
  background: #fff;
  color: #23513d;
}

.auth-switch:not(:disabled):hover {
  background: #edf2ef;
}

button:disabled {
  border-color: #d6dfdb;
  background: #e9efeb;
  color: #51665c;
  cursor: default;
}

:is(input, button):focus-visible {
  outline: 2px solid #28664d;
  outline-offset: 2px;
}

.auth-error {
  margin: 0;
  padding: 0.625rem 0.75rem;
  border-radius: 0.625rem;
  background: #fff0ec;
  color: #8c3628;
  font-size: 0.875rem;
}

@media (max-width: 760px) {
  .auth-card {
    padding: 0.875rem;
  }

  .auth-card,
  form {
    gap: 0.75rem;
  }

  form > div {
    gap: 0.25rem;
  }
}
</style>
