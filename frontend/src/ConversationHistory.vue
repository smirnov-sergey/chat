<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import {
  listConversationMessages,
  sendConversationMessage,
  type ConversationMessage,
} from './api/conversations'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[]; nextCursor: number | null }

const props = defineProps<{ conversationId: number; title: string }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<HistoryState>({ status: 'loading' })
const controller = new AbortController()
const draft = ref('')
const pendingAction = ref<'sending' | 'loading-older' | null>(null)
const olderLoadFailed = ref(false)
const sendError = ref<'invalid-message' | 'unavailable' | 'unconfirmed' | null>(null)

const sendErrors = {
  'invalid-message': 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.',
  unavailable: 'Переписка недоступна.',
  unconfirmed: 'Не удалось подтвердить отправку. Перед повтором обновите историю.',
}

async function requestPage(beforeId?: number) {
  const page = await listConversationMessages(props.conversationId, controller.signal, beforeId)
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
      state.value = {
        status: 'ready',
        messages: [...page.messages].reverse(),
        nextCursor: page.next_cursor,
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

async function loadOlder() {
  const history = state.value
  if (history.status !== 'ready' || history.nextCursor === null || pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'loading-older'
  olderLoadFailed.value = false
  try {
    const page = await requestPage(history.nextCursor)
    if (page !== null) {
      const olderMessages = [...page.messages].reverse()
      state.value = {
        status: 'ready',
        messages: [...olderMessages, ...history.messages],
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
      state.value = { ...history, messages: [...history.messages, result.message] }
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

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section aria-labelledby="conversation-history-title">
    <h2 id="conversation-history-title">{{ title }}</h2>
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
          v-if="sendError === 'unconfirmed'"
          type="button"
          :disabled="pendingAction !== null"
          @click="load"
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
