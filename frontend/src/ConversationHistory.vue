<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { getCurrentUser } from './api/auth'
import {
  advanceConversationReadMarker,
  listConversationMessages,
  openConversationEvents,
  sendConversationMessage,
  type ConversationMessage,
  type MessageHistoryCursor,
} from './api/conversations'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[]; nextCursor: number | null }

const props = defineProps<{ conversationId: number; title: string; isVisible: boolean }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<HistoryState>({ status: 'loading' })
const controller = new AbortController()
const draft = ref('')
const pendingAction = ref<'sending' | 'loading-older' | null>(null)
const olderLoadFailed = ref(false)
const newLoadFailed = ref(false)
const isLoadingNew = ref(false)
const streamStopped = ref(false)
const sendError = ref<'invalid-message' | 'unavailable' | 'unconfirmed' | null>(null)
let events: EventSource | null = null
// Only history reads advance this cursor. A send can return a higher ID before earlier messages arrive.
const lastHistoryId = ref(0)
const isPageVisible = ref(document.visibilityState !== 'hidden')
const readMarkerFailed = ref(false)
let confirmedReadId = 0
let savingReadMarker = false
let newMessagesRequested = false
let checkingSession = false

const sendErrors = {
  'invalid-message': 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.',
  unavailable: 'Переписка недоступна.',
  unconfirmed: 'Не удалось подтвердить отправку. Перед повтором обновите историю.',
}

async function requestPage(cursor?: MessageHistoryCursor) {
  const page = await listConversationMessages(props.conversationId, controller.signal, cursor)
  if (controller.signal.aborted) {
    return null
  }
  if (page === null) {
    emit('session-expired')
  }

  return page
}

async function load() {
  if (pendingAction.value !== null) {
    return
  }

  state.value = { status: 'loading' }
  olderLoadFailed.value = false
  try {
    const page = await requestPage()
    if (page !== null) {
      lastHistoryId.value = page.messages[0]?.id ?? 0
      state.value = {
        status: 'ready',
        messages: [...page.messages].reverse(),
        nextCursor: page.next_cursor,
      }
      if (newMessagesRequested) {
        void loadNewMessages()
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

function mergeMessages(messages: ConversationMessage[]) {
  const history = state.value
  if (history.status !== 'ready' || messages.length === 0) {
    return
  }

  const byId = new Map(history.messages.map((message) => [message.id, message]))
  for (const message of messages) {
    byId.set(message.id, message)
  }
  state.value = { ...history, messages: [...byId.values()].sort((a, b) => a.id - b.id) }
}

async function loadNewMessages() {
  newMessagesRequested = true
  if (isLoadingNew.value || state.value.status !== 'ready' || controller.signal.aborted) {
    return
  }

  isLoadingNew.value = true
  newLoadFailed.value = false
  try {
    while (newMessagesRequested) {
      newMessagesRequested = false
      const page = await requestPage({ after_id: lastHistoryId.value })
      if (page === null) {
        return
      }

      if (page.next_cursor !== null && page.next_cursor <= lastHistoryId.value) {
        throw new Error('Message history cursor did not advance')
      }
      lastHistoryId.value = page.next_cursor ?? page.messages.at(-1)?.id ?? lastHistoryId.value
      mergeMessages(page.messages)

      if (page.next_cursor !== null) {
        newMessagesRequested = true
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      newLoadFailed.value = true
    }
  } finally {
    isLoadingNew.value = false
  }
}

function updatePageVisibility() {
  isPageVisible.value = document.visibilityState !== 'hidden'
}

async function saveReadMarker() {
  if (savingReadMarker || !props.isVisible || !isPageVisible.value || controller.signal.aborted) {
    return
  }

  savingReadMarker = true
  readMarkerFailed.value = false
  try {
    while (props.isVisible && isPageVisible.value && lastHistoryId.value > confirmedReadId) {
      const messageId = lastHistoryId.value
      const result = await advanceConversationReadMarker(props.conversationId, messageId, controller.signal)
      if (controller.signal.aborted) {
        return
      }
      if (result === 'session-expired') {
        emit('session-expired')
        return
      }
      confirmedReadId = messageId
    }
  } catch {
    if (!controller.signal.aborted) {
      readMarkerFailed.value = true
    }
  } finally {
    savingReadMarker = false
  }
}

watch([lastHistoryId, () => props.isVisible, isPageVisible], saveReadMarker, { flush: 'post' })

async function loadOlder() {
  const history = state.value
  if (history.status !== 'ready' || history.nextCursor === null || pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'loading-older'
  olderLoadFailed.value = false
  try {
    const page = await requestPage({ before_id: history.nextCursor })
    const current = state.value
    if (page !== null && current.status === 'ready') {
      const olderMessages = [...page.messages].reverse()
      state.value = {
        status: 'ready',
        messages: [...olderMessages, ...current.messages],
        nextCursor: page.next_cursor,
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      olderLoadFailed.value = true
    }
  } finally {
    pendingAction.value = null
  }
}

async function send() {
  const history = state.value
  if (history.status !== 'ready' || draft.value === '' || pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'sending'
  sendError.value = null
  try {
    const result = await sendConversationMessage(props.conversationId, draft.value, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result.status === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result.status === 'sent') {
      mergeMessages([result.message])
      draft.value = ''
    } else {
      sendError.value = result.status
    }
  } catch {
    if (!controller.signal.aborted) {
      sendError.value = 'unconfirmed'
    }
  } finally {
    pendingAction.value = null
  }
}

async function handleStreamError() {
  if (controller.signal.aborted) {
    return
  }

  streamStopped.value = events?.readyState === EventSource.CLOSED
  if (checkingSession) {
    return
  }

  checkingSession = true
  try {
    const user = await getCurrentUser(controller.signal)
    if (user === null && !controller.signal.aborted) {
      events?.close()
      emit('session-expired')
    }
  } catch {
    // Keep the session until the server confirms that it expired.
  } finally {
    checkingSession = false
  }
}

function connectToEvents() {
  if (events && events.readyState !== EventSource.CLOSED) {
    return
  }

  streamStopped.value = false
  events = openConversationEvents(props.conversationId)
  events?.addEventListener('open', loadNewMessages)
  events?.addEventListener('messages_changed', loadNewMessages)
  events?.addEventListener('error', handleStreamError)
}

onMounted(() => {
  document.addEventListener('visibilitychange', updatePageVisibility)
  connectToEvents()
  void load()
})
onUnmounted(() => {
  document.removeEventListener('visibilitychange', updatePageVisibility)
  events?.close()
  controller.abort()
})
</script>

<template>
  <section aria-labelledby="conversation-history-title">
    <h2 id="conversation-history-title">{{ title }}</h2>
    <div v-if="streamStopped">
      <p role="status">Поток новых сообщений закрыт.</p>
      <button type="button" @click="connectToEvents">Подключиться снова</button>
    </div>
    <p v-if="state.status === 'loading'" role="status">Загружаем сообщения…</p>
    <div v-else-if="state.status === 'error'">
      <p role="alert">Не удалось загрузить сообщения.</p>
      <button type="button" @click="load">Повторить</button>
    </div>
    <template v-else-if="state.status === 'ready'">
      <button
        v-if="state.nextCursor !== null"
        type="button"
        :disabled="pendingAction !== null"
        @click="loadOlder"
      >
        {{ pendingAction === 'loading-older' ? 'Загружаем…' : 'Загрузить более ранние сообщения' }}
      </button>
      <p v-if="olderLoadFailed" role="alert">Не удалось загрузить более ранние сообщения.</p>
      <p v-if="newLoadFailed" role="alert">Не удалось загрузить новые сообщения.</p>
      <div v-if="readMarkerFailed">
        <p role="alert">Не удалось отметить переписку прочитанной.</p>
        <button type="button" @click="saveReadMarker">Повторить отметку чтения</button>
      </div>
      <ul v-if="state.messages.length">
        <li v-for="message in state.messages" :key="message.id" class="message">
          {{ message.text }}
        </li>
      </ul>
      <p v-else role="status">В этой переписке пока нет сообщений.</p>
      <form @submit.prevent="send">
        <label for="message-draft">Сообщение</label>
        <textarea
          id="message-draft"
          v-model="draft"
          :disabled="pendingAction === 'sending'"
          required
        ></textarea>
        <button type="submit" :disabled="pendingAction !== null || draft === ''">
          {{ pendingAction === 'sending' ? 'Отправляем…' : 'Отправить' }}
        </button>
        <p v-if="sendError" role="alert">{{ sendErrors[sendError] }}</p>
        <button
          v-if="sendError === 'unconfirmed' || newLoadFailed"
          type="button"
          :disabled="isLoadingNew"
          @click="loadNewMessages"
        >
          Обновить историю
        </button>
      </form>
    </template>
  </section>
</template>

<style scoped>
.message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

form {
  display: grid;
  gap: 0.5rem;
}

textarea {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  min-height: 5rem;
  resize: vertical;
}

form button {
  justify-self: start;
}
</style>
