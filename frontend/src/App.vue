<script setup lang="ts">
import { onMounted, ref } from 'vue'
import LoginForm from './LoginForm.vue'
import { getCurrentUsername, logout } from './api/auth'
import { getHealth } from './api/health'

type SessionState =
  | { status: 'loading' | 'guest' | 'error' }
  | { status: 'signed-in'; username: string }

const session = ref<SessionState>({ status: 'loading' })
const isLoggingOut = ref(false)
const logoutFailed = ref(false)
const status = ref<'loading' | 'ok' | 'error'>('loading')
const statusText = {
  loading: 'Проверяем ответ сервера…',
  ok: 'Сервер отвечает: ok',
  error: 'Не удалось получить статус сервера',
}

onMounted(async () => {
  try {
    status.value = await getHealth()
  } catch {
    status.value = 'error'
  }
})

onMounted(async () => {
  try {
    const username = await getCurrentUsername()
    if (username === null) {
      session.value = { status: 'guest' }
    } else {
      showSignedInUser(username)
    }
  } catch {
    session.value = { status: 'error' }
  }
})

function showSignedInUser(username: string) {
  session.value = { status: 'signed-in', username }
}

async function signOut() {
  if (isLoggingOut.value) {
    return
  }

  isLoggingOut.value = true
  logoutFailed.value = false
  try {
    await logout()
    session.value = { status: 'guest' }
  } catch {
    logoutFailed.value = true
  } finally {
    isLoggingOut.value = false
  }
}
</script>

<template>
  <main>
    <h1>Chat</h1>
    <p role="status">{{ statusText[status] }}</p>
    <p v-if="session.status === 'loading'" role="status">Проверяем сессию…</p>
    <LoginForm v-else-if="session.status === 'guest'" @signed-in="showSignedInUser" />
    <div v-else-if="session.status === 'signed-in'">
      <p role="status">Вы вошли как {{ session.username }}</p>
      <button type="button" :disabled="isLoggingOut" @click="signOut">
        {{ isLoggingOut ? 'Выходим…' : 'Выйти' }}
      </button>
      <p v-if="logoutFailed" role="alert">Не удалось выйти. Попробуйте ещё раз.</p>
    </div>
    <p v-else role="alert">Не удалось проверить сессию. Обновите страницу.</p>
  </main>
</template>
