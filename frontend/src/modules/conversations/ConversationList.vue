<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import GroupSettings from '../groups/GroupSettings.vue'
import MessageEditedIndicator from './MessageEditedIndicator.vue'
import MessageReadReceipt from './MessageReadReceipt.vue'
import UserAutocomplete from '../users/UserAutocomplete.vue'
import UserMultiSelect from '../users/UserMultiSelect.vue'
import type { UserSearchResult } from '../users/api'
import { createGroupConversation } from '../groups/api'
import type { ConversationMessage } from './messagesApi'
import { getMessageFileLabel, isMessageImage } from './messageFile'
import {
  createDirectConversation,
  createPersonalConversation,
  listConversations,
  openConversationListEvents,
  type ConversationSummary,
} from './api'

type ListState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; conversations: ConversationSummary[] }

const props = defineProps<{ currentUserId: number; currentUsername: string }>()
const emit = defineEmits<{ 'session-expired': []; 'list-invalidated': [] }>()
const state = ref<ListState>({ status: 'loading' })
const controller = new AbortController()
let activeListRequest: AbortController | undefined
let listEvents: EventSource | null = null
let refreshRequested = false
const refreshFailed = ref(false)
const listRevision = ref(0)
const streamStopped = ref(false)
const selectedConversationId = ref<number | null>(null)
const showHistoryOnMobile = ref(false)
const narrowViewport = typeof window.matchMedia === 'function'
  ? window.matchMedia('(max-width: 760px)')
  : null
const isNarrowViewport = ref(narrowViewport?.matches ?? false)
const sidebarHeading = useTemplateRef('sidebarHeading')
const backButton = useTemplateRef('backButton')
const selectedConversation = computed(() => {
  if (state.value.status === 'ready') {
    return state.value.conversations.find(
      (conversation) => conversation.id === selectedConversationId.value,
    )
  }
})
const recipientUsername = ref('')
const pendingAction = ref<'direct' | 'favorites' | 'group' | null>(null)
const dialogFeedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const favoritesOpenFailed = ref(false)
const groupName = ref('')
const groupInvitees = ref<UserSearchResult[]>([])
const groupError = ref<
  'invitee-count' | 'invalid-group' | 'invitee-not-found' | 'unconfirmed' | null
>(null)

const directErrors = {
  'invalid-recipient': 'Проверьте имя пользователя. Диалог с собой недоступен.',
  'not-found': 'Диалог недоступен. Проверьте имя пользователя собеседника.',
}

const groupErrors = {
  'invitee-count': 'Укажите от 1 до 49 приглашённых пользователей.',
  'invalid-group': 'Проверьте название и имена пользователей. Укажите каждого приглашённого один раз.',
  'invitee-not-found': 'Один или несколько приглашённых пользователей не найдены.',
  unconfirmed: 'Не удалось подтвердить создание группы. Перед повтором обновите список переписок.',
}

function conversationInitial(title: string) {
  return Array.from(title.trim())[0]?.toLocaleUpperCase('ru-RU') ?? ''
}

function messagePreview(message: ConversationMessage) {
  if (message.kind === 'sent' && message.file) {
    const label = getMessageFileLabel(message.file.mime_type)
    if (label !== undefined) {
      const text = message.text || (isMessageImage(message.file.mime_type) ? '' : message.file.filename)
      return text === '' ? label : `${label}: ${text}`
    }
  }
  return message.text
}

function hasPreviewReadReceipt(conversation: ConversationSummary) {
  return conversation.type !== 'personal' && conversation.last_message?.kind === 'sent' &&
    conversation.last_message.sender_user_id === props.currentUserId
}

function hasPreviewEditedIndicator(conversation: ConversationSummary) {
  return conversation.last_message?.kind === 'sent' && Boolean(conversation.last_message.edited_at)
}

function isPreviewRead(conversation: ConversationSummary) {
  const marker = conversation.type === 'group'
    ? conversation.group_max_read_message_id
    : conversation.peer_last_read_message_id
  return marker !== undefined && conversation.last_message !== null && conversation.last_message.id <= marker
}

function conversationDescription(conversation: ConversationSummary) {
  const ids = []
  if (conversation.has_unread) {
    ids.push(`conversation-unread-${conversation.id}`)
  }
  if (hasPreviewEditedIndicator(conversation)) {
    ids.push(`conversation-edited-${conversation.id}`)
  }
  if (hasPreviewReadReceipt(conversation)) {
    ids.push(`conversation-receipt-${conversation.id}`)
  }
  return ids.join(' ') || undefined
}

async function openConversation(conversationId: number) {
  selectedConversationId.value = conversationId
  showHistoryOnMobile.value = true
  await nextTick()
  backButton.value?.focus()
}

async function openAfterRefresh(conversationId: number) {
  await load()
  if (!controller.signal.aborted) {
    await openConversation(conversationId)
  }
}

async function backToConversations() {
  showHistoryOnMobile.value = false
  await nextTick()
  sidebarHeading.value?.focus()
}

function closeConversation() {
  selectedConversationId.value = null
  void backToConversations()
}

function onGroupLeft(conversationId: number) {
  if (selectedConversationId.value === conversationId) {
    closeConversation()
  }
  if (state.value.status === 'ready') {
    state.value = {
      status: 'ready',
      conversations: state.value.conversations.filter((conversation) => conversation.id !== conversationId),
    }
  }
  void load()
}

async function load() {
  activeListRequest?.abort()
  const request = new AbortController()
  activeListRequest = request
  refreshRequested = false
  refreshFailed.value = false
  if (state.value.status !== 'ready') {
    state.value = { status: 'loading' }
  }

  try {
    const conversations = await listConversations(request.signal)
    if (request.signal.aborted) {
      return
    }
    if (conversations === null) {
      refreshRequested = false
      listEvents?.close()
      emit('session-expired')
      return
    }
    const hadOpenGroup = selectedConversation.value?.type === 'group'
    state.value = { status: 'ready', conversations }
    listRevision.value++
    if (hadOpenGroup && !selectedConversation.value) {
      closeConversation()
    }
  } catch {
    if (request.signal.aborted) {
      return
    }
    if (state.value.status === 'ready') {
      refreshFailed.value = true
    } else {
      state.value = { status: 'error' }
    }
  } finally {
    if (activeListRequest === request) {
      activeListRequest = undefined
      if (refreshRequested && !controller.signal.aborted) {
        void load()
      }
    }
  }
}

function requestListRefresh() {
  if (controller.signal.aborted) {
    return
  }

  emit('list-invalidated')
  if (activeListRequest) {
    refreshRequested = true
  } else {
    void load()
  }
}

function connectToListEvents() {
  if (listEvents && listEvents.readyState !== EventSource.CLOSED) {
    return
  }

  streamStopped.value = false
  listEvents = openConversationListEvents()
  listEvents?.addEventListener('open', requestListRefresh)
  listEvents?.addEventListener('conversations_changed', requestListRefresh)
  listEvents?.addEventListener('error', () => {
    streamStopped.value = listEvents?.readyState === EventSource.CLOSED
    requestListRefresh()
  })
}

async function startDialog() {
  if (pendingAction.value !== null || state.value.status !== 'ready') {
    return
  }

  pendingAction.value = 'direct'
  dialogFeedback.value = null
  try {
    const result = await createDirectConversation(recipientUsername.value, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result !== 'ready') {
      dialogFeedback.value = { role: 'alert', message: directErrors[result] }
      return
    }

    recipientUsername.value = ''
    dialogFeedback.value = { role: 'status', message: 'Диалог готов.' }
    await load()
  } catch {
    if (!controller.signal.aborted) {
      dialogFeedback.value = { role: 'alert', message: 'Не удалось начать диалог. Попробуйте ещё раз.' }
    }
  } finally {
    pendingAction.value = null
  }
}

async function openNewConversation(action: 'favorites' | 'group') {
  if (pendingAction.value !== null || state.value.status !== 'ready') {
    return
  }

  const usernames =
    action === 'group' ? groupInvitees.value.map((user) => user.username) : []
  if (action === 'group' && (usernames.length === 0 || usernames.length > 49)) {
    groupError.value = 'invitee-count'
    return
  }

  pendingAction.value = action
  if (action === 'favorites') {
    favoritesOpenFailed.value = false
  } else {
    groupError.value = null
  }

  try {
    const result =
      action === 'favorites'
        ? await createPersonalConversation(controller.signal)
        : await createGroupConversation({ name: groupName.value, usernames }, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === null) {
      emit('session-expired')
      return
    }
    if (typeof result === 'string') {
      groupError.value = result
      return
    }

    if (action === 'group') {
      groupName.value = ''
      groupInvitees.value = []
    }
    await openAfterRefresh(result)
  } catch {
    if (!controller.signal.aborted) {
      if (action === 'favorites') {
        favoritesOpenFailed.value = true
      } else {
        groupError.value = 'unconfirmed'
      }
    }
  } finally {
    pendingAction.value = null
  }
}

function updateViewport(event: MediaQueryListEvent) {
  isNarrowViewport.value = event.matches
}

onMounted(() => {
  narrowViewport?.addEventListener('change', updateViewport)
  connectToListEvents()
  void load()
})
onUnmounted(() => {
  narrowViewport?.removeEventListener('change', updateViewport)
  listEvents?.close()
  controller.abort()
  activeListRequest?.abort()
})
defineExpose({ refresh: load, openAfterRefresh })
</script>

<template>
  <div
    class="conversation-workspace"
    :class="{ 'is-history-visible': showHistoryOnMobile && selectedConversation }"
  >
    <section class="conversation-sidebar" aria-labelledby="conversations-title">
      <h2 id="conversations-title" ref="sidebarHeading" class="sidebar-title" tabindex="-1">Переписки</h2>
      <div v-if="streamStopped">
        <p role="status">Поток обновлений списка закрыт.</p>
        <button class="button" type="button" @click="connectToListEvents">Подключить обновления списка</button>
      </div>
      <p v-if="state.status === 'loading'" role="status">Загружаем переписки…</p>
      <div v-else-if="state.status === 'error'">
        <p role="alert">Не удалось загрузить переписки.</p>
        <button class="button" type="button" @click="load">Повторить</button>
      </div>
      <template v-else-if="state.status === 'ready'">
        <div v-if="refreshFailed">
          <p role="alert">Не удалось обновить переписки.</p>
          <button class="button" type="button" @click="load">Повторить</button>
        </div>
        <ul v-if="state.conversations.length" class="conversation-list">
          <li v-for="conversation in state.conversations" :key="conversation.id">
            <button
              type="button"
              :aria-current="conversation.id === selectedConversationId ? 'true' : undefined"
              :aria-labelledby="`conversation-title-${conversation.id}`"
              :aria-describedby="conversationDescription(conversation)"
              :disabled="pendingAction === 'favorites' || pendingAction === 'group'"
              @click="openConversation(conversation.id)"
            >
              <span
                class="conversation-avatar"
                :data-type="conversation.type"
                :data-initial="conversationInitial(conversation.title)"
                aria-hidden="true"
              ></span>
              <span class="conversation-summary">
                <span
                  :id="`conversation-title-${conversation.id}`"
                  class="conversation-title"
                  :class="{ 'conversation-title-unread': conversation.has_unread }"
                >
                  {{ conversation.title }}
                </span>
                <span v-if="conversation.last_message" class="conversation-preview-line">
                  <span class="conversation-preview">{{ messagePreview(conversation.last_message) }}</span>
                  <MessageEditedIndicator
                    v-if="hasPreviewEditedIndicator(conversation)"
                    :id="`conversation-edited-${conversation.id}`"
                  />
                  <MessageReadReceipt
                    v-if="hasPreviewReadReceipt(conversation)"
                    :id="`conversation-receipt-${conversation.id}`"
                    :read="isPreviewRead(conversation)"
                  />
                </span>
              </span>
              <span
                v-if="conversation.has_unread"
                :id="`conversation-unread-${conversation.id}`"
                class="conversation-unread"
              >
                <span class="conversation-unread-label">Непрочитано</span>
              </span>
            </button>
          </li>
        </ul>
        <p v-else role="status">У вас пока нет переписок.</p>
        <template v-if="!state.conversations.some((conversation) => conversation.type === 'personal')">
          <button
            class="button favorites-action"
            type="button"
            :disabled="pendingAction !== null"
            @click="openNewConversation('favorites')"
          >
            {{ pendingAction === 'favorites' ? 'Открываем «Избранное»…' : 'Открыть «Избранное»' }}
          </button>
          <p v-if="favoritesOpenFailed" role="alert">
            Не удалось открыть «Избранное». Попробуйте ещё раз.
          </p>
        </template>
      </template>
      <div class="sidebar-actions">
        <details>
          <summary>Новый диалог</summary>
          <form aria-label="Начать прямой диалог" @submit.prevent="startDialog">
            <UserAutocomplete
              id="recipient-username"
              v-model="recipientUsername"
              label="Имя пользователя собеседника"
              name="recipient_username"
              :disabled="pendingAction === 'direct'"
              required
              @session-expired="emit('session-expired')"
            />
            <button
              class="button button--primary"
              type="submit"
              :disabled="pendingAction !== null || state.status !== 'ready'"
            >
              {{ pendingAction === 'direct' ? 'Открываем диалог…' : 'Начать диалог' }}
            </button>
            <p v-if="dialogFeedback" :role="dialogFeedback.role">{{ dialogFeedback.message }}</p>
          </form>
        </details>
        <details>
          <summary id="create-group-title">Новая группа</summary>
          <form aria-labelledby="create-group-title" @submit.prevent="openNewConversation('group')">
            <label class="field-label" for="group-name">Название группы</label>
            <input id="group-name" v-model="groupName" class="field" :disabled="pendingAction === 'group'" required />
            <UserMultiSelect
              id="group-invitees"
              v-model="groupInvitees"
              label="Имена пользователей для приглашения"
              :max-users="49"
              :disabled="pendingAction === 'group'"
              @session-expired="emit('session-expired')"
            />
            <button
              class="button button--primary"
              type="submit"
              :disabled="pendingAction !== null || state.status !== 'ready'"
            >
              {{ pendingAction === 'group' ? 'Создаём группу…' : 'Создать группу' }}
            </button>
            <p v-if="groupError" role="alert">{{ groupErrors[groupError] }}</p>
            <button
              v-if="groupError === 'unconfirmed' && state.status === 'ready'"
              class="button"
              type="button"
              :disabled="pendingAction !== null"
              @click="load"
            >
              Обновить список переписок
            </button>
          </form>
        </details>
      </div>
      <div v-if="$slots.default" class="sidebar-invitations">
        <slot />
      </div>
    </section>
    <div v-if="selectedConversation" class="conversation-pane">
      <ConversationHistory
        :key="selectedConversation.id"
        :conversation-id="selectedConversation.id"
        :conversation-type="selectedConversation.type"
        :current-user-id="currentUserId"
        :current-username="currentUsername"
        :first-unread-message-id="selectedConversation.first_unread_message_id"
        :peer-last-read-message-id="selectedConversation.peer_last_read_message_id"
        :group-max-read-message-id="selectedConversation.group_max_read_message_id"
        :list-revision="listRevision"
        :title="selectedConversation.title"
        :is-visible="!isNarrowViewport || showHistoryOnMobile"
        @session-expired="emit('session-expired')"
      >
        <template #back>
          <button
            ref="backButton"
            class="button conversation-back"
            type="button"
            aria-label="К списку переписок"
            @click="backToConversations"
          ></button>
        </template>
      </ConversationHistory>
      <GroupSettings
        v-if="selectedConversation.type === 'group'"
        :key="`settings-${selectedConversation.id}`"
        :conversation-id="selectedConversation.id"
        :current-user-id="currentUserId"
        :name="selectedConversation.title"
        @renamed="load"
        @left="onGroupLeft"
        @session-expired="emit('session-expired')"
      />
    </div>
    <p v-else class="conversation-placeholder">Выберите переписку, чтобы прочитать сообщения.</p>
  </div>
</template>

<style scoped>
.conversation-workspace {
  display: grid;
  grid-template-columns: minmax(0, 20rem) minmax(0, 1fr);
  gap: 1rem;
  align-items: start;
}

.conversation-sidebar,
.conversation-pane,
.conversation-placeholder {
  min-width: 0;
  overflow-wrap: anywhere;
}

.conversation-sidebar {
  padding: 0.875rem;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: var(--color-surface);
  color: var(--color-text);
}

.sidebar-title {
  margin: 0 0 0.75rem;
  padding: 0.125rem 0.25rem;
  font-size: 1.125rem;
  line-height: 1.4;
}

.conversation-list {
  display: grid;
  gap: 0.125rem;
  max-height: min(54vh, 32rem);
  margin: 0 0 0.75rem;
  padding: 0.25rem;
  overflow: auto;
  list-style: none;
}

.conversation-list button {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 0.625rem;
  width: 100%;
  min-height: 3.375rem;
  padding: 0.375rem 0.5rem;
  border: 1px solid transparent;
  border-radius: 0.625rem;
  background: var(--color-surface);
  color: var(--color-text);
  text-align: start;
  cursor: pointer;
}

.conversation-list button:not(:disabled):hover {
  background: #f0f5f2;
}

.conversation-list button[aria-current='true'] {
  border-color: #b6d2c3;
  background: #d7ecdf;
}

.conversation-avatar {
  display: grid;
  place-items: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: 50%;
  background: #e0eee8;
  color: var(--color-accent);
  font-weight: 700;
}

.conversation-avatar::before {
  content: attr(data-initial);
}

.conversation-avatar[data-type='group'] {
  background: #f0e9df;
  color: #674a2d;
}

.conversation-avatar[data-type='personal'] {
  background: #e5e9f1;
  color: #364d73;
}

.conversation-summary {
  display: grid;
  gap: 0.125rem;
  min-width: 0;
}

.conversation-title,
.conversation-preview {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.conversation-title {
  font-weight: 700;
  line-height: 1.3;
}

.conversation-preview-line {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  min-width: 0;
}

.conversation-preview-line .message-read-receipt {
  flex: none;
}

.conversation-title-unread {
  color: var(--color-accent-strong);
}

.conversation-preview {
  flex: 1;
  min-width: 0;
  color: var(--color-text-muted);
  font-size: 0.875rem;
  line-height: 1.3;
}

.conversation-unread {
  padding: 0.125rem 0.375rem;
  border-radius: 0.75rem;
  background: var(--color-accent-strong);
  color: var(--color-on-action);
  font-size: 0.6875rem;
  font-weight: 600;
}

.favorites-action {
  width: 100%;
}

.sidebar-actions,
.sidebar-invitations {
  display: grid;
  gap: 0.375rem;
  margin-block-start: 0.875rem;
  padding-block-start: 0.75rem;
  border-block-start: 1px solid var(--color-border);
}

.sidebar-actions details {
  border-radius: 0.625rem;
  background: #f3f7f5;
}

.sidebar-actions summary {
  padding: 0.625rem 0.75rem;
  color: var(--color-accent-strong);
  font-size: 0.875rem;
  font-weight: 600;
  cursor: pointer;
}

.sidebar-invitations :deep(h2) {
  margin: 0.125rem 0 0.5rem;
  font-size: 0.875rem;
}

.sidebar-invitations :deep(p) {
  margin-block: 0.375rem;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.sidebar-invitations :deep(ul) {
  margin: 0;
  padding: 0;
  list-style: none;
}

.sidebar-invitations :deep(li) {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
  padding-block: 0.375rem;
}

.sidebar-invitations :deep(li span) {
  flex-basis: 100%;
  font-weight: 600;
}

.conversation-sidebar form {
  display: grid;
  gap: 0.5rem;
  padding: 0 0.75rem 0.75rem;
  font-size: 0.875rem;
}

.conversation-sidebar form button {
  justify-self: start;
}

.conversation-list button:disabled {
  opacity: 0.65;
  cursor: default;
}

.conversation-list button:focus-visible,
.conversation-sidebar :is(summary, h2):focus-visible {
  outline: 2px solid var(--color-accent);
  outline-offset: 2px;
}

.conversation-placeholder {
  display: grid;
  min-height: min(36rem, 72vh);
  place-items: center;
  margin: 0;
  padding-inline: 1rem;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: #edf2ef;
  color: #38564a;
  text-align: center;
}

.conversation-back {
  display: none;
}

@media (max-width: 760px) {
  .conversation-workspace {
    grid-template-columns: minmax(0, 1fr);
  }

  .conversation-sidebar {
    padding: 0.625rem;
  }

  .conversation-list {
    max-height: none;
    overflow: visible;
  }

  .conversation-list button {
    box-sizing: border-box;
    grid-template-columns: auto minmax(0, 1fr) 0.625rem;
    min-height: 2.75rem;
    gap: 0.75rem;
  }

  .conversation-title {
    display: -webkit-box;
    overflow-wrap: anywhere;
    white-space: normal;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
  }

  .conversation-unread {
    justify-self: center;
    width: 0.625rem;
    height: 0.625rem;
    padding: 0;
  }

  .conversation-unread-label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  .sidebar-actions summary {
    box-sizing: border-box;
    min-height: 2.75rem;
  }

  .conversation-workspace.is-history-visible .conversation-sidebar,
  .conversation-workspace:not(.is-history-visible) .conversation-pane,
  .conversation-placeholder {
    display: none;
  }

  .conversation-back {
    box-sizing: border-box;
    display: grid;
    flex-shrink: 0;
    width: 2.75rem;
    height: 2.75rem;
    padding: 0;
    place-items: center;
    border-color: transparent;
    background: #edf2ef;
    color: var(--color-accent);
  }

  .conversation-back::before {
    width: 0.625rem;
    height: 0.625rem;
    margin-inline-start: 0.25rem;
    border-block-end: 2px solid currentColor;
    border-inline-start: 2px solid currentColor;
    transform: rotate(45deg);
    content: '';
  }
}
</style>
