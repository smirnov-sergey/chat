<script setup lang="ts">
import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import AuthForm from './modules/auth/AuthForm.vue'
import ConversationList from './modules/conversations/ConversationList.vue'
import GroupInvitations from './modules/groups/GroupInvitations.vue'
import JoinGroupInvitation from './modules/groups/JoinGroupInvitation.vue'
import NotificationList from './modules/notifications/NotificationList.vue'
import ProfilePhoto from './modules/profile/ProfilePhoto.vue'
import { getCurrentUser, logout, type CurrentUser } from './modules/auth/api'
import { getHealth } from './app/health'

type SessionState =
  | { status: 'loading' | 'guest' | 'error' }
  | { status: 'signed-in'; user: CurrentUser }

const session = ref<SessionState>({ status: 'loading' })
const conversationList = useTemplateRef('conversationList')
const inviteToken = ref(readInviteToken())
const invitationsVersion = ref(0)
const showNotifications = ref(false)
const notificationsRevision = ref(0)
const showProfile = ref(false)
const isLoggingOut = ref(false)
const logoutFailed = ref(false)
const healthCheckFailed = ref(false)

onMounted(async () => {
  try {
    await getHealth()
  } catch {
    healthCheckFailed.value = true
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
  <main class="chat-app" :class="{ 'auth-page': session.status !== 'signed-in' }">
    <header class="app-heading" :class="{ 'workspace-heading': session.status === 'signed-in' }">
      <h1>Chat</h1>
      <div v-if="session.status === 'signed-in'" class="session-controls">
        <p class="session-user" role="status">Вы вошли как <strong>{{ session.user.username }}</strong></p>
        <button
          class="button"
          type="button"
          :aria-expanded="showNotifications"
          :aria-controls="showNotifications ? 'notification-list' : undefined"
          @click="showNotifications = !showNotifications"
        >
          Уведомления
        </button>
        <button
          class="button"
          type="button"
          :aria-expanded="showProfile"
          aria-controls="current-profile"
          @click="showProfile = !showProfile"
        >
          Профиль
        </button>
        <button class="button session-logout" type="button" :disabled="isLoggingOut" @click="signOut">
          {{ isLoggingOut ? 'Выходим…' : 'Выйти' }}
        </button>
      </div>
    </header>
    <p v-if="healthCheckFailed" class="server-error" role="alert">Сервер недоступен.</p>
    <p v-if="session.status === 'loading'" role="status">Проверяем сессию…</p>
    <template v-else-if="session.status === 'guest'">
      <p v-if="isLoggingOut" role="status">Выходим…</p>
      <template v-else>
        <p v-if="inviteToken" class="auth-invite-hint">
          Войдите или зарегистрируйтесь, чтобы вступить в группу по ссылке.
        </p>
        <AuthForm @signed-in="showSignedInUser" />
      </template>
    </template>
    <div v-else-if="session.status === 'signed-in'">
      <p v-if="logoutFailed" class="logout-error" role="alert">Не удалось выйти. Попробуйте ещё раз.</p>
      <JoinGroupInvitation
        v-if="inviteToken"
        :key="inviteToken"
        :token="inviteToken"
        @joined="openJoinedGroup"
        @dismiss="clearInviteToken"
        @session-expired="showLoginForm"
      />
      <section :hidden="!showProfile" id="current-profile" class="current-profile" aria-labelledby="current-profile-title">
        <h2 id="current-profile-title">Мой профиль</h2>
        <div class="profile-content">
          <ProfilePhoto v-if="showProfile" :user-id="session.user.id" @session-expired="showLoginForm" />
          <dl class="profile-fields">
            <div class="profile-field">
              <dt>Отображаемое имя</dt>
              <dd>{{ session.user.name }}</dd>
            </div>
            <div class="profile-field">
              <dt>Имя пользователя</dt>
              <dd>{{ session.user.username }}</dd>
            </div>
            <div class="profile-field">
              <dt>Дата регистрации</dt>
              <dd>
                <time :datetime="session.user.created_at">
                  {{ new Date(session.user.created_at).toLocaleDateString('ru-RU', { dateStyle: 'long' }) }}
                </time>
              </dd>
            </div>
          </dl>
        </div>
      </section>
      <NotificationList
        v-if="showNotifications"
        :revision="notificationsRevision"
        @session-expired="showLoginForm"
      />
      <ConversationList
        ref="conversationList"
        :current-user-id="session.user.id"
        :current-username="session.user.username"
        @list-invalidated="notificationsRevision++"
        @session-expired="showLoginForm"
      >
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

.auth-page {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 1rem;
  max-width: none;
  min-height: calc(100svh - 1rem);
  padding: clamp(1rem, 5vw, 3rem);
  background:
    radial-gradient(ellipse at 18% 8%, #d2e8dc, transparent 53%),
    radial-gradient(ellipse at 92% 93%, #e9e2d4, transparent 49%),
    #eef3ef;
  color: var(--color-text);
}

.auth-page .app-heading {
  box-sizing: border-box;
  width: min(100%, 26rem);
  padding-inline: 0.25rem;
}

.app-heading h1 {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  margin: 0;
  font-size: 1.375rem;
  letter-spacing: -0.035em;
}

.app-heading h1::before {
  display: block;
  width: 1.875rem;
  height: 1.875rem;
  border-radius: 0.625rem 0.625rem 0.625rem 0.1875rem;
  background:
    linear-gradient(#fff, #fff) center 40% / 0.875rem 2px no-repeat,
    linear-gradient(#fff, #fff) 42% 60% / 0.625rem 2px no-repeat,
    var(--color-accent);
  content: '';
}

.server-error {
  margin: 0 0 1rem;
  padding: 0.625rem 0.875rem;
  border-radius: 0.625rem;
  background: var(--color-danger-surface);
  color: var(--color-danger);
  font-size: 0.8125rem;
}

.auth-page .server-error {
  box-sizing: border-box;
  width: min(100%, 26rem);
  margin: 0;
}

.auth-invite-hint {
  box-sizing: border-box;
  width: min(100%, 26rem);
  margin: 0;
  padding: 0.625rem 0.875rem;
  border: 1px solid #b6d2c3;
  border-radius: 0.625rem;
  background: #e5f1ea;
  color: var(--color-accent-strong);
  font-size: 0.875rem;
}

.workspace-heading {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 0.75rem 1rem;
  margin-block-end: 1rem;
  padding: 0.75rem clamp(0.75rem, 3vw, 1.25rem);
  border-radius: 1rem;
  background: #193e31;
  color: #f3faf6;
}

.session-controls {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: center;
  min-width: 0;
}

.session-user {
  margin: 0;
  padding-inline-end: 0.25rem;
  color: #e1efe7;
  font-size: 0.875rem;
  overflow-wrap: anywhere;
}

.session-controls .button {
  border-color: #507468;
  background: #295243;
  color: #f3faf6;
}

.session-controls .button:not(:disabled):hover {
  background: #386252;
}

.session-controls .button[aria-expanded='true'] {
  border-color: #b6d2c3;
  background: #d7ecdf;
  color: #193e31;
}

.session-controls .button[aria-expanded='true']:hover {
  background: #e5f1ea;
}

.session-controls .session-logout {
  background: transparent;
}

.session-controls .button:focus-visible {
  outline-color: #d7ecdf;
}

.session-controls .button:disabled {
  opacity: 0.65;
}

.logout-error {
  margin: 0 0 1rem;
  padding: 0.625rem 0.875rem;
  border-radius: 0.625rem;
  background: var(--color-danger-surface);
  color: var(--color-danger);
}

.current-profile {
  margin-block: 0.75rem 1rem;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: var(--color-surface);
  color: var(--color-text);
}

.current-profile h2 {
  margin: 0;
  padding: 1rem 1.25rem;
  border-block-end: 1px solid var(--color-border);
  font-size: 1.125rem;
}

.profile-content {
  display: grid;
  grid-template-columns: minmax(0, 19rem) minmax(0, 1fr);
  gap: 1.25rem;
  align-items: start;
  padding: clamp(0.75rem, 3vw, 1.25rem);
}

.profile-fields {
  margin: 0;
}

.profile-field {
  padding: 0.625rem 0;
  overflow-wrap: anywhere;
}

.profile-field + .profile-field {
  border-block-start: 1px solid var(--color-border);
}

.profile-field dt {
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.profile-field dd {
  margin: 0.125rem 0 0;
  font-weight: 600;
}

@media (max-width: 760px) {
  .auth-page {
    justify-content: flex-start;
    gap: 0.75rem;
    padding: clamp(0.75rem, 3svh, 1.5rem) 0.75rem 0.75rem;
  }

  .session-user {
    flex-basis: 100%;
  }

  .current-profile h2 {
    padding: 0.875rem 0.75rem;
  }

  .profile-content {
    grid-template-columns: minmax(0, 1fr);
    gap: 0.75rem;
    padding: 0.75rem;
  }
}

.chat-app :deep(button),
.chat-app :deep(input),
.chat-app :deep(textarea) {
  font: inherit;
}
</style>
