<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { listGroupMessageReaders, type GroupMember } from '../../api/conversations'

type ReadersState =
  | { status: 'loading' }
  | { status: 'ready'; readers: GroupMember[] }
  | { status: 'error'; message: string }

const props = defineProps<{ conversationId: number; messageId: number; listRevision?: number }>()
const emit = defineEmits<{ close: []; 'session-expired': [] }>()
const state = ref<ReadersState>({ status: 'loading' })
let activeRequest: AbortController | undefined

async function load() {
  activeRequest?.abort()
  const request = new AbortController()
  activeRequest = request
  if (state.value.status !== 'ready') {
    state.value = { status: 'loading' }
  }

  try {
    const result = await listGroupMessageReaders(props.conversationId, props.messageId, request.signal)
    if (request.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'error', message: 'Сессия истекла.' }
      emit('session-expired')
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Список прочитавших недоступен.' }
    } else {
      state.value = { status: 'ready', readers: result }
    }
  } catch {
    if (!request.signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось загрузить список прочитавших.' }
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
    }
  }
}

onMounted(load)
watch(() => props.listRevision, load)
onUnmounted(() => activeRequest?.abort())
</script>

<template>
  <section
    :id="`message-readers-${messageId}`"
    class="message-readers"
    :aria-labelledby="`message-readers-title-${messageId}`"
    @keydown.esc.stop="emit('close')"
  >
    <div class="readers-heading">
      <h3 :id="`message-readers-title-${messageId}`">Прочитали</h3>
      <button class="button readers-close" type="button" @click="emit('close')">Закрыть</button>
    </div>
    <p v-if="state.status === 'loading'" role="status">Загружаем список…</p>
    <template v-else-if="state.status === 'ready'">
      <ul v-if="state.readers.length" class="reader-list">
        <li v-for="reader in state.readers" :key="reader.user_id">{{ reader.username }}</li>
      </ul>
      <p v-else role="status">Пока никто не прочитал.</p>
    </template>
    <template v-else>
      <p role="alert">{{ state.message }}</p>
      <button class="button" type="button" @click="load">Повторить</button>
    </template>
  </section>
</template>

<style scoped>
.message-readers {
  display: grid;
  gap: 0.5rem;
  margin-block-start: 0.375rem;
  padding: 0.625rem;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  color: var(--color-text);
  font-size: 0.875rem;
  overflow-wrap: anywhere;
}

.readers-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.readers-heading h3 {
  margin: 0;
  font-size: inherit;
}

.readers-close {
  font-size: 0.8125rem;
}

.reader-list {
  display: grid;
  gap: 0.25rem;
  max-block-size: 12rem;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
</style>
