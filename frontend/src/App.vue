<script setup lang="ts">
import { onMounted, ref, useTemplateRef } from 'vue'
import AuthForm from './AuthForm.vue'
import ConversationList from './ConversationList.vue'
import GroupInvitations from './GroupInvitations.vue'
import { getCurrentUser, logout, type CurrentUser } from './api/auth'
import { getHealth } from './api/health'

type SessionState =
  | { status: 'loading' | 'guest' | 'error' }
  | { status: 'signed-in'; user: CurrentUser }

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
    const user = await getCurrentUser()
    if (user === null) {
      showLoginForm()
    } else {
      showSignedInUser(user)
    }
  } catch {
    session.value = { status: 'error' }
  }
})

function showSignedInUser(user: CurrentUser) {
  logoutFailed.value = false
  session.value = { status: 'signed-in', user }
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
  <main class="chat-app">
    <h1>Chat</h1>
    <p role="status">{{ statusText[status] }}</p>
    <p v-if="session.status === 'loading'" role="status">Проверяем сессию…</p>
    <template v-else-if="session.status === 'guest'">
      <p v-if="isLoggingOut" role="status">Выходим…</p>
      <AuthForm v-else @signed-in="showSignedInUser" />
    </template>
    <div v-else-if="session.status === 'signed-in'">
      <div class="session-controls">
        <p role="status">Вы вошли как {{ session.user.username }}</p>
        <button type="button" :disabled="isLoggingOut" @click="signOut">
          {{ isLoggingOut ? 'Выходим…' : 'Выйти' }}
        </button>
      </div>
      <p v-if="logoutFailed" role="alert">Не удалось выйти. Попробуйте ещё раз.</p>
      <ConversationList ref="conversationList" :current-user-id="session.user.id" @session-expired="showLoginForm">
        <GroupInvitations @accepted="conversationList?.refresh()" @session-expired="showLoginForm" />
      </ConversationList>
    </div>
    <p v-else role="alert">Не удалось проверить сессию. Обновите страницу.</p>
  </main>
</template>

<style scoped>
.chat-app {
  box-sizing: border-box;
  max-width: 76rem;
  margin-inline: auto;
  padding: 0.75rem clamp(0.5rem, 3vw, 1.5rem) 2rem;
  color: #172033;
  font: 1rem/1.5 system-ui, sans-serif;
}

.session-controls {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
  align-items: center;
  margin-block: 0.5rem 1rem;
}

.session-controls p {
  margin: 0;
  overflow-wrap: anywhere;
}

.chat-app :deep(button),
.chat-app :deep(input),
.chat-app :deep(textarea) {
  font: inherit;
}
</style>
