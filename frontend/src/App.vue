<script setup lang="ts">
import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import AuthForm from './AuthForm.vue'
import ConversationList from './ConversationList.vue'
import GroupInvitations from './GroupInvitations.vue'
import JoinGroupInvitation from './JoinGroupInvitation.vue'
import NotificationList from './NotificationList.vue'
import ProfilePhoto from './ProfilePhoto.vue'
import { getCurrentUser, logout, type CurrentUser } from './api/auth'
import { getHealth } from './api/health'

type SessionState =
  | { status: 'loading' | 'guest' | 'error' }
  | { status: 'signed-in'; user: CurrentUser }

const session = ref<SessionState>({ status: 'loading' })
const conversationList = useTemplateRef('conversationList')
const inviteToken = ref(readInviteToken())
const invitationsVersion = ref(0)
const showNotifications = ref(false)
const showProfile = ref(false)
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
  showNotifications.value = false
  showProfile.value = false
  session.value = { status: 'guest' }
}

function readInviteToken() {
  return new URLSearchParams(window.location.hash.slice(1)).get('invite') || null
}

function syncInviteToken() {
  inviteToken.value = readInviteToken()
}

function clearInviteToken() {
  if (readInviteToken() === inviteToken.value) {
    const url = new URL(window.location.href)
    const params = new URLSearchParams(url.hash.slice(1))
    params.delete('invite')
    url.hash = params.toString()
    window.history.replaceState(window.history.state, '', url)
  }
  syncInviteToken()
}

function openJoinedGroup(conversationId: number) {
  clearInviteToken()
  invitationsVersion.value++
  void conversationList.value?.openAfterRefresh(conversationId)
}

onMounted(() => window.addEventListener('hashchange', syncInviteToken))
onUnmounted(() => window.removeEventListener('hashchange', syncInviteToken))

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
      <template v-else>
        <p v-if="inviteToken">Войдите или зарегистрируйтесь, чтобы вступить в группу по ссылке.</p>
        <AuthForm @signed-in="showSignedInUser" />
      </template>
    </template>
    <div v-else-if="session.status === 'signed-in'">
      <div class="session-controls">
        <p role="status">Вы вошли как {{ session.user.username }}</p>
        <button type="button" :disabled="isLoggingOut" @click="signOut">
          {{ isLoggingOut ? 'Выходим…' : 'Выйти' }}
        </button>
        <button
          type="button"
          :aria-expanded="showNotifications"
          :aria-controls="showNotifications ? 'notification-list' : undefined"
          @click="showNotifications = !showNotifications"
        >
          Уведомления
        </button>
        <button
          type="button"
          :aria-expanded="showProfile"
          aria-controls="current-profile"
          @click="showProfile = !showProfile"
        >
          Профиль
        </button>
      </div>
      <p v-if="logoutFailed" role="alert">Не удалось выйти. Попробуйте ещё раз.</p>
      <JoinGroupInvitation
        v-if="inviteToken"
        :key="inviteToken"
        :token="inviteToken"
        @joined="openJoinedGroup"
        @dismiss="clearInviteToken"
        @session-expired="showLoginForm"
      />
      <section :hidden="!showProfile" id="current-profile" aria-labelledby="current-profile-title">
        <h2 id="current-profile-title">Мой профиль</h2>
        <ProfilePhoto v-if="showProfile" :user-id="session.user.id" @session-expired="showLoginForm" />
        <dl>
          <dt>Отображаемое имя</dt>
          <dd>{{ session.user.name }}</dd>
          <dt>Имя пользователя</dt>
          <dd>{{ session.user.username }}</dd>
          <dt>Дата регистрации</dt>
          <dd>
            <time :datetime="session.user.created_at">
              {{ new Date(session.user.created_at).toLocaleDateString('ru-RU', { dateStyle: 'long' }) }}
            </time>
          </dd>
        </dl>
      </section>
      <NotificationList v-if="showNotifications" @session-expired="showLoginForm" />
      <ConversationList ref="conversationList" :current-user-id="session.user.id" @session-expired="showLoginForm">
        <GroupInvitations
          :key="invitationsVersion"
          @accepted="conversationList?.refresh()"
          @session-expired="showLoginForm"
        />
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
