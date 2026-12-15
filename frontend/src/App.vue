<script setup lang="ts">
import { onMounted, ref, useTemplateRef } from 'vue'
import AuthForm from './AuthForm.vue'
import ConversationList from './ConversationList.vue'
import GroupInvitations from './GroupInvitations.vue'
import { getCurrentUsername, logout } from './api/auth'
import { getHealth } from './api/health'

type SessionState =
  | { status: 'loading' | 'guest' | 'error' }
  | { status: 'signed-in'; username: string }

const session = ref<SessionState>({ status: 'loading' })
const conversationList = useTemplateRef('conversationList')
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
      showLoginForm()
    } else {
      showSignedInUser(username)
    }
  } catch {
    session.value = { status: 'error' }
  }
})

function showSignedInUser(username: string) {
  logoutFailed.value = false
  session.value = { status: 'signed-in', username }
}

function showLoginForm() {
  session.value = { status: 'guest' }
}

async function signOut() {
  if (isLoggingOut.value) {
    return
  }

  isLoggingOut.value = true
  logoutFailed.value = false
  try {
    await logout()
    showLoginForm()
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
    <template v-else-if="session.status === 'guest'">
      <p v-if="isLoggingOut" role="status">Выходим…</p>
      <AuthForm v-else @signed-in="showSignedInUser" />
    </template>
    <div v-else-if="session.status === 'signed-in'">
      <p role="status">Вы вошли как {{ session.username }}</p>
      <button type="button" :disabled="isLoggingOut" @click="signOut">
        {{ isLoggingOut ? 'Выходим…' : 'Выйти' }}
      </button>
      <p v-if="logoutFailed" role="alert">Не удалось выйти. Попробуйте ещё раз.</p>
      <GroupInvitations @accepted="conversationList?.refresh()" @session-expired="showLoginForm" />
      <ConversationList ref="conversationList" @session-expired="showLoginForm" />
    </div>
    <p v-else role="alert">Не удалось проверить сессию. Обновите страницу.</p>
  </main>
</template>
