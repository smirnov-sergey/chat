<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import MessageEditedIndicator from './MessageEditedIndicator.vue'
import MessageImage from './MessageImage.vue'
import { loadConversationMessageContext, reconcileConversationMessages, type ConversationMessage } from '../../api/conversations'

type ContextState =
  | { status: 'loading' }
  | { status: 'ready'; messages: ConversationMessage[] }
  | { status: 'error'; message: string }

const props = defineProps<{ conversationId: number; messageId: number; deletionRevision?: number; editingRevision?: number }>()
const emit = defineEmits<{ back: []; 'session-expired': []; 'message-unavailable': [messageId: number] }>()
const contextBody = useTemplateRef('contextBody')
const state = ref<ContextState>({ status: 'loading' })
let activeRequest: AbortController | undefined
let reconciliationRequested = false
const reconciliationFailed = ref(false)
const messageDateTime = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short' })

async function load() {
  activeRequest?.abort()
  reconciliationRequested = false
  reconciliationFailed.value = false
  const request = new AbortController()
  activeRequest = request
  state.value = { status: 'loading' }

  try {
    const result = await loadConversationMessageContext(props.conversationId, props.messageId, request.signal)
    if (request.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'error', message: 'Сессия истекла.' }
      emit('session-expired')
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Сообщение недоступно.' }
      emit('message-unavailable', props.messageId)
    } else {
      state.value = { status: 'ready', messages: result }
      await nextTick()
      if (!request.signal.aborted) {
        const body = contextBody.value
        const selected = body?.querySelector<HTMLElement>('[aria-current="location"]')
        if (body && selected) {
          const offset = selected.getBoundingClientRect().top - body.getBoundingClientRect().top
          body.scrollTop += offset - (body.clientHeight - selected.offsetHeight) / 2
          selected.focus({ preventScroll: true })
        }
      }
    }
  } catch {
    if (!request.signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось загрузить историю вокруг сообщения.' }
      request.abort()
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
      void reconcileContext()
    }
  }
}

function requestContextReconciliation() {
  reconciliationRequested = true
  void reconcileContext()
}

async function reconcileContext() {
  if (!reconciliationRequested || activeRequest || state.value.status !== 'ready') {
    return
  }
  const request = new AbortController()
  activeRequest = request
  reconciliationFailed.value = false
  try {
    while (reconciliationRequested && state.value.status === 'ready') {
      reconciliationRequested = false
      const messages: ConversationMessage[] = state.value.messages
      const result = await reconcileConversationMessages(
        props.conversationId, messages.map((message) => message.id), request.signal,
      )
      if (request.signal.aborted) {
        return
      }
      if (result === null) {
        state.value = { status: 'error', message: 'Сессия истекла.' }
        emit('session-expired')
        return
      }
      const { deletedIds } = result
      if (deletedIds.includes(props.messageId)) {
        state.value = { status: 'error', message: 'Сообщение недоступно.' }
        emit('message-unavailable', props.messageId)
        return
      }
      const byId = new Map(messages.map((message) => [message.id, message]))
      const hasEdits = result.messages.some((message) => {
        const previous = byId.get(message.id)
        return previous?.text !== message.text || previous?.edited_at !== message.edited_at || previous?.file?.id !== message.file?.id
      })
      if (deletedIds.length > 0 || hasEdits) {
        const removedIds = new Set(deletedIds)
        const body = contextBody.value
        const anchor = body && Array.from(body.querySelectorAll<HTMLElement>('[data-context-message-id]')).find((element) =>
          !removedIds.has(Number(element.dataset.contextMessageId)) &&
          element.getBoundingClientRect().bottom > body.getBoundingClientRect().top)
        const previousTop = anchor?.getBoundingClientRect().top
        state.value = { status: 'ready', messages: result.messages }
        await nextTick()
        if (!request.signal.aborted && body && anchor && previousTop !== undefined && body.contains(anchor)) {
          body.scrollTop += anchor.getBoundingClientRect().top - previousTop
        }
      }
    }
  } catch {
    if (!request.signal.aborted) {
      reconciliationFailed.value = true
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
    }
  }
}

onMounted(load)
watch([() => props.deletionRevision, () => props.editingRevision], requestContextReconciliation)
onUnmounted(() => activeRequest?.abort())
</script>

<template>
  <section class="message-context" aria-labelledby="message-context-title" @keydown.esc.stop="emit('back')">
    <header class="message-context-heading">
      <h4 id="message-context-title">История вокруг сообщения</h4>
      <button class="button" type="button" @click="emit('back')">К результатам</button>
    </header>
    <p v-if="state.status === 'loading'" role="status">Загружаем историю…</p>
    <template v-else-if="state.status === 'error'">
      <p role="alert">{{ state.message }}</p>
      <button class="button message-context-retry" type="button" @click="load">Повторить</button>
    </template>
    <div v-else ref="contextBody" class="message-context-body" role="region" aria-label="Фрагмент истории" tabindex="0">
      <div v-if="reconciliationFailed">
        <p role="alert">Не удалось обновить фрагмент истории.</p>
        <button class="button" type="button" @click="requestContextReconciliation">Повторить обновление</button>
      </div>
      <ul class="message-context-list">
        <li
          v-for="message in state.messages"
          :key="message.id"
          :data-context-message-id="message.id"
          :class="{ 'context-message-selected': message.id === messageId, 'context-message-system': message.kind !== 'sent' }"
          :aria-current="message.id === messageId ? 'location' : undefined"
          :tabindex="message.id === messageId ? -1 : undefined"
        >
          <div v-if="message.kind === 'sent'" class="context-message-meta">
            <span>{{ message.sender_username || `Пользователь ${message.sender_user_id}` }}</span>
            <span class="message-timestamp">
              <MessageEditedIndicator v-if="message.edited_at" />
              <time :datetime="message.created_at">{{ messageDateTime.format(new Date(message.created_at)) }}</time>
            </span>
          </div>
          <MessageImage
            v-if="message.kind === 'sent' && message.file"
            :conversation-id="message.conversation_id"
            :message-id="message.id"
            :file="message.file"
          />
          <p v-if="message.text !== ''" class="context-message-text">{{ message.text }}</p>
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.message-context {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 0.75rem;
  min-width: 0;
  min-height: 0;
}

.message-context-heading,
.context-message-meta {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 0.5rem;
}

.message-context-heading h4,
.message-context p {
  margin: 0;
}

.message-context-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 0.5rem;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
  background: #edf2ef;
  overscroll-behavior-y: contain;
}

.message-context-list {
  display: grid;
  gap: 0.5rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.message-context-list li {
  padding: 0.625rem;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  overflow-wrap: anywhere;
}

.message-context-list .context-message-selected {
  border-color: var(--color-accent);
  background: #d7ecdf;
}

.message-context-list .context-message-system {
  background: #e2ebe6;
  text-align: center;
  color: var(--color-text-muted);
}

.context-message-meta {
  margin-block-end: 0.25rem;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.message-context-list p {
  white-space: pre-wrap;
}

.message-image + .context-message-text {
  margin-block-start: 0.375rem;
}
</style>
