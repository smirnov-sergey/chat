<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import GroupSettings from './GroupSettings.vue'
import { parseInviteeUsernames } from './groupInvitees'
import {
  createDirectConversation,
  createGroupConversation,
  createPersonalConversation,
  listConversations,
  openConversationListEvents,
  type ConversationSummary,
} from './api/conversations'

type ListState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; conversations: ConversationSummary[] }

defineProps<{ currentUserId: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<ListState>({ status: 'loading' })
const controller = new AbortController()
let activeListRequest: AbortController | undefined
let listEvents: EventSource | null = null
let refreshRequested = false
const refreshFailed = ref(false)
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
const groupInvitees = ref('')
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
    action === 'group' ? parseInviteeUsernames(groupInvitees.value) : []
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
      groupInvitees.value = ''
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
      <h2 id="conversations-title" ref="sidebarHeading" tabindex="-1">Переписки</h2>
      <div v-if="streamStopped">
        <p role="status">Поток обновлений списка закрыт.</p>
        <button type="button" @click="connectToListEvents">Подключить обновления списка</button>
      </div>
      <p v-if="state.status === 'loading'" role="status">Загружаем переписки…</p>
      <div v-else-if="state.status === 'error'">
        <p role="alert">Не удалось загрузить переписки.</p>
        <button type="button" @click="load">Повторить</button>
      </div>
      <template v-else-if="state.status === 'ready'">
        <div v-if="refreshFailed">
          <p role="alert">Не удалось обновить переписки.</p>
          <button type="button" @click="load">Повторить</button>
        </div>
        <ul v-if="state.conversations.length" class="conversation-list">
          <li v-for="conversation in state.conversations" :key="conversation.id">
            <button
              type="button"
              :aria-current="conversation.id === selectedConversationId ? 'true' : undefined"
              :aria-labelledby="`conversation-title-${conversation.id}`"
              :aria-describedby="conversation.has_unread ? `conversation-unread-${conversation.id}` : undefined"
              :disabled="pendingAction === 'favorites' || pendingAction === 'group'"
              @click="openConversation(conversation.id)"
            >
              <span :id="`conversation-title-${conversation.id}`">{{ conversation.title }}</span>
              <span
                v-if="conversation.has_unread"
                :id="`conversation-unread-${conversation.id}`"
                class="conversation-unread"
              >
                Непрочитано
              </span>
            </button>
          </li>
        </ul>
        <p v-else role="status">У вас пока нет переписок.</p>
        <template v-if="!state.conversations.some((conversation) => conversation.type === 'personal')">
          <button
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
      <slot />
      <form aria-label="Начать прямой диалог" @submit.prevent="startDialog">
        <label for="recipient-username">Имя пользователя собеседника</label>
        <input
          id="recipient-username"
          v-model="recipientUsername"
          name="recipient_username"
          :disabled="pendingAction === 'direct'"
          required
        />
        <button type="submit" :disabled="pendingAction !== null || state.status !== 'ready'">
          {{ pendingAction === 'direct' ? 'Открываем диалог…' : 'Начать диалог' }}
        </button>
        <p v-if="dialogFeedback" :role="dialogFeedback.role">{{ dialogFeedback.message }}</p>
      </form>
      <form aria-labelledby="create-group-title" @submit.prevent="openNewConversation('group')">
        <h3 id="create-group-title">Новая группа</h3>
        <label for="group-name">Название группы</label>
        <input id="group-name" v-model="groupName" :disabled="pendingAction === 'group'" required />
        <label for="group-invitees">Имена пользователей для приглашения</label>
        <textarea
          id="group-invitees"
          v-model="groupInvitees"
          aria-describedby="group-invitees-hint"
          :disabled="pendingAction === 'group'"
          required
        ></textarea>
        <small id="group-invitees-hint">От 1 до 49 имён через запятую или по одному на строку.</small>
        <button type="submit" :disabled="pendingAction !== null || state.status !== 'ready'">
          {{ pendingAction === 'group' ? 'Создаём группу…' : 'Создать группу' }}
        </button>
        <p v-if="groupError" role="alert">{{ groupErrors[groupError] }}</p>
        <button
          v-if="groupError === 'unconfirmed' && state.status === 'ready'"
          type="button"
          :disabled="pendingAction !== null"
          @click="load"
        >
          Обновить список переписок
        </button>
      </form>
    </section>
    <div v-if="selectedConversation" class="conversation-pane">
      <button ref="backButton" class="conversation-back" type="button" @click="backToConversations">
        К списку переписок
      </button>
      <ConversationHistory
        :key="selectedConversation.id"
        :conversation-id="selectedConversation.id"
        :current-user-id="currentUserId"
        :title="selectedConversation.title"
        :is-visible="!isNarrowViewport || showHistoryOnMobile"
        @session-expired="emit('session-expired')"
      />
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
  gap: 1.5rem;
  align-items: start;
}

.conversation-sidebar,
.conversation-pane,
.conversation-placeholder {
  min-width: 0;
  overflow-wrap: anywhere;
}

.conversation-sidebar {
  padding-inline-end: 1rem;
  border-inline-end: 1px solid #cbd5e1;
}

.conversation-list {
  display: grid;
  gap: 0.25rem;
  padding: 0;
  list-style: none;
}

.conversation-list button {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 0.25rem 0.5rem;
  width: 100%;
  padding: 0.5rem 0.75rem;
  border: 1px solid #cbd5e1;
  border-radius: 0.375rem;
  background: #fff;
  color: #172033;
  text-align: start;
  overflow-wrap: anywhere;
}

.conversation-list button[aria-current='true'] {
  border-color: #2563eb;
  background: #eaf2ff;
  font-weight: 600;
}

.conversation-unread {
  padding: 0.125rem 0.5rem;
  border-radius: 0.75rem;
  background: #dbeafe;
  color: #1e3a8a;
  font-size: 0.8125rem;
  font-weight: 600;
}

.conversation-sidebar form {
  display: grid;
  gap: 0.375rem;
  margin-block-start: 1rem;
}

.conversation-sidebar form button {
  justify-self: start;
}

.conversation-sidebar input,
.conversation-sidebar textarea {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
}

.conversation-back {
  display: none;
}

@media (max-width: 760px) {
  .conversation-workspace {
    grid-template-columns: minmax(0, 1fr);
  }

  .conversation-sidebar {
    padding-inline-end: 0;
    border-inline-end: 0;
  }

  .conversation-workspace.is-history-visible .conversation-sidebar,
  .conversation-workspace:not(.is-history-visible) .conversation-pane,
  .conversation-placeholder {
    display: none;
  }

  .conversation-back {
    display: inline-block;
  }
}
</style>
