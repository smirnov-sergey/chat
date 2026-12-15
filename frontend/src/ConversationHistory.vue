<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import {
  listConversationMessages,
  sendConversationMessage,
  type ConversationMessage,
} from './api/conversations'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[] }

const props = defineProps<{ conversationId: number; title: string }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<HistoryState>({ status: 'loading' })
const controller = new AbortController()
const draft = ref('')
const isSending = ref(false)
const sendError = ref<'invalid-message' | 'unavailable' | 'unconfirmed' | null>(null)

const sendErrors = {
  'invalid-message': 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.',
  unavailable: 'Переписка недоступна.',
  unconfirmed: 'Не удалось подтвердить отправку. Перед повтором обновите историю.',
}

async function load() {
  state.value = { status: 'loading' }
  try {
    const page = await listConversationMessages(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (page === null) {
      emit('session-expired')
      return
    }

    state.value = { status: 'ready', messages: [...page.messages].reverse() }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

async function send() {
  const history = state.value
  if (history.status !== 'ready' || draft.value === '' || isSending.value) {
    return
  }

  isSending.value = true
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
      state.value = { status: 'ready', messages: [...history.messages, result.message] }
      draft.value = ''
    } else {
      sendError.value = result.status
    }
  } catch {
    if (!controller.signal.aborted) {
      sendError.value = 'unconfirmed'
    }
  } finally {
    isSending.value = false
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
      <ul v-if="state.messages.length">
        <li v-for="message in state.messages" :key="message.id" class="message">
          {{ message.text }}
        </li>
      </ul>
      <p v-else role="status">В этой переписке пока нет сообщений.</p>
      <form @submit.prevent="send">
        <label for="message-draft">Сообщение</label>
        <textarea id="message-draft" v-model="draft" :disabled="isSending" required></textarea>
        <button type="submit" :disabled="isSending || draft === ''">
          {{ isSending ? 'Отправляем…' : 'Отправить' }}
        </button>
        <p v-if="sendError" role="alert">{{ sendErrors[sendError] }}</p>
        <button v-if="sendError === 'unconfirmed'" type="button" @click="load">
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
</style>
