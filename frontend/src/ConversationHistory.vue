<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { listConversationMessages, type ConversationMessage } from './api/conversations'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[] }

const props = defineProps<{ conversationId: number; title: string }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<HistoryState>({ status: 'loading' })
const controller = new AbortController()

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
    </template>
  </section>
</template>

<style scoped>
.message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
