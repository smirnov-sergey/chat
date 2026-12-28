<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import ConversationMessageContext from './ConversationMessageContext.vue'
import MessageEditedIndicator from './MessageEditedIndicator.vue'
import { reconcileConversationMessages, searchConversationMessages, type ConversationMessage, type ConversationMessagePage } from '../../api/conversations'

type SearchState =
  | { status: 'idle' }
  | { status: 'loading'; query: string }
  | { status: 'ready'; query: string; page: ConversationMessagePage }
  | { status: 'error'; message: string; query?: string }
type ResultsReconciliation = 'deletion' | 'refresh'

const props = defineProps<{ conversationId: number; deletionRevision?: number; editingRevision?: number }>()
const emit = defineEmits<{ close: []; 'session-expired': [] }>()
const searchField = useTemplateRef('searchField')
const searchPanel = useTemplateRef('searchPanel')
const query = ref('')
const state = ref<SearchState>({ status: 'idle' })
const loadingMore = ref(false)
const moreFailed = ref(false)
const checkingResults = ref(false)
const reconciliationFailed = ref(false)
let reconciliationRequested: ResultsReconciliation | undefined
let loadedPages = 0
const unavailableIds = new Set<number>()
const selectedMessageId = ref<number | null>(null)
let resultsScrollPosition: { top: number; anchorId?: string; anchorOffset?: number } | undefined
let activeRequest: AbortController | undefined

const invalidQuery = 'Введите от 3 до 100 символов для поиска.'
const messageDateTime = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short' })

function highlightParts(text: string, searchQuery: string) {
  const escapedQuery = searchQuery.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return text.split(new RegExp(`(${escapedQuery})`, 'giu'))
}

async function search(text: string) {
  const normalized = text.trim()
  if (state.value.status === 'loading' && state.value.query === normalized) {
    return
  }

  activeRequest?.abort()
  activeRequest = undefined
  reconciliationRequested = undefined
  loadedPages = 0
  unavailableIds.clear()
  checkingResults.value = false
  reconciliationFailed.value = false
  selectedMessageId.value = null
  resultsScrollPosition = undefined
  loadingMore.value = false
  moreFailed.value = false
  const length = Array.from(normalized).length
  if (length < 3 || length > 100 || normalized.includes('\0')) {
    state.value = { status: 'error', message: invalidQuery }
    return
  }

  const request = new AbortController()
  activeRequest = request
  state.value = { status: 'loading', query: normalized }
  try {
    const result = await searchConversationMessages(props.conversationId, normalized, request.signal)
    if (request.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
    } else if (result === 'invalid-query') {
      state.value = { status: 'error', message: invalidQuery }
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Переписка недоступна.', query: normalized }
    } else {
      loadedPages = 1
      state.value = { status: 'ready', query: normalized, page: result }
    }
  } catch {
    if (!request.signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось выполнить поиск.', query: normalized }
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
      void reconcileResults()
    }
  }
}

async function loadMore() {
  const current = state.value
  if (current.status !== 'ready' || current.page.next_cursor === null || activeRequest) {
    return
  }

  const cursor = current.page.next_cursor
  const request = new AbortController()
  activeRequest = request
  loadingMore.value = true
  moreFailed.value = false
  try {
    const result = await searchConversationMessages(props.conversationId, current.query, request.signal, cursor)
    if (request.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Переписка недоступна.', query: current.query }
    } else if (result === 'invalid-query' || (result.next_cursor !== null && result.next_cursor >= cursor)) {
      moreFailed.value = true
    } else {
      loadedPages++
      state.value = {
        ...current,
        page: {
          messages: [...current.page.messages, ...result.messages].filter((message) => !unavailableIds.has(message.id)),
          next_cursor: result.next_cursor,
        },
      }
    }
  } catch {
    if (!request.signal.aborted) {
      moreFailed.value = true
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
      loadingMore.value = false
      void reconcileResults()
    }
  }
}

async function removeUnavailableResults(messageIds: number[]) {
  if (state.value.status !== 'ready' || messageIds.length === 0) {
    return
  }
  for (const id of messageIds) {
    unavailableIds.add(id)
  }
  const page = state.value.page
  await replaceResults({ ...page, messages: page.messages.filter((message) => !unavailableIds.has(message.id)) })
}

async function replaceResults(page: ConversationMessagePage) {
  const current = state.value
  if (current.status !== 'ready') {
    return
  }
  const retainedIds = new Set(page.messages.map((message) => message.id))
  const panel = searchPanel.value
  const anchor = panel && selectedMessageId.value === null
    ? Array.from(panel.querySelectorAll<HTMLElement>('[data-search-result-id]')).find((element) =>
      retainedIds.has(Number(element.dataset.searchResultId)) &&
      element.getBoundingClientRect().bottom > panel.getBoundingClientRect().top)
    : undefined
  const previousTop = anchor?.getBoundingClientRect().top
  const focused = document.activeElement?.closest<HTMLElement>('[data-search-result-id]')
  const restoreFocus = selectedMessageId.value === null && focused && panel?.contains(focused) &&
    !retainedIds.has(Number(focused.dataset.searchResultId))
  state.value = { ...current, page }

  await nextTick()
  if (panel && anchor && previousTop !== undefined && panel.contains(anchor) && selectedMessageId.value === null) {
    panel.scrollTop += anchor.getBoundingClientRect().top - previousTop
  }
  if (restoreFocus && selectedMessageId.value === null && document.activeElement === document.body) {
    searchField.value?.focus({ preventScroll: true })
  }
}

function requestResultsReconciliation(mode: ResultsReconciliation) {
  if (mode === 'refresh' || !reconciliationRequested) {
    reconciliationRequested = mode
  }
  void reconcileResults()
}

async function refreshResults(searchQuery: string, signal: AbortSignal) {
  const messages: ConversationMessage[] = []
  let cursor: number | undefined
  let nextCursor: number | null = null
  for (let index = 0; index < loadedPages; index++) {
    const result = await searchConversationMessages(props.conversationId, searchQuery, signal, cursor)
    if (signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
      return
    }
    if (result === 'not-found') {
      state.value = { status: 'error', message: 'Переписка недоступна.', query: searchQuery }
      return
    }
    if (result === 'invalid-query' || (cursor !== undefined && result.next_cursor !== null && result.next_cursor >= cursor)) {
      throw new Error('Unexpected search refresh response')
    }
    if (reconciliationRequested === 'refresh') {
      return
    }
    messages.push(...result.messages)
    nextCursor = result.next_cursor
    if (nextCursor === null) {
      break
    }
    cursor = nextCursor
  }
  await replaceResults({ messages: messages.filter((message) => !unavailableIds.has(message.id)), next_cursor: nextCursor })
  if (!signal.aborted) {
    moreFailed.value = false
  }
}

async function reconcileResults() {
  if (!reconciliationRequested || activeRequest || state.value.status !== 'ready') {
    return
  }

  const request = new AbortController()
  activeRequest = request
  checkingResults.value = true
  reconciliationFailed.value = false
  let attempted: ResultsReconciliation | undefined
  try {
    while (!request.signal.aborted && reconciliationRequested && state.value.status === 'ready') {
      attempted = reconciliationRequested
      reconciliationRequested = undefined
      if (attempted === 'refresh') {
        await refreshResults(state.value.query, request.signal)
        if (request.signal.aborted) {
          return
        }
        continue
      }
      const result = await reconcileConversationMessages(
        props.conversationId, state.value.page.messages.map((message) => message.id), request.signal,
      )
      if (request.signal.aborted) {
        return
      }
      if (result === null) {
        state.value = { status: 'idle' }
        emit('session-expired')
        return
      }
      await removeUnavailableResults(result.deletedIds)
    }
  } catch {
    if (!request.signal.aborted) {
      if (attempted === 'refresh' || !reconciliationRequested) {
        reconciliationRequested = attempted
      }
      reconciliationFailed.value = true
    }
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
      checkingResults.value = false
    }
  }
}

async function openContext(messageId: number) {
  if (loadingMore.value) {
    activeRequest?.abort()
    activeRequest = undefined
    loadingMore.value = false
  }
  const panel = searchPanel.value
  if (panel) {
    const bounds = panel.getBoundingClientRect()
    const anchor = Array.from(panel.querySelectorAll<HTMLElement>('[data-search-result-id]')).find((element) => {
      const rect = element.getBoundingClientRect()
      return rect.height > 0 && rect.bottom > bounds.top && rect.top < bounds.bottom
    })
    resultsScrollPosition = {
      top: panel.scrollTop,
      anchorId: anchor?.dataset.searchResultId,
      anchorOffset: anchor ? anchor.getBoundingClientRect().top - bounds.top : undefined,
    }
  }
  selectedMessageId.value = messageId
  void reconcileResults()
  await nextTick()
  if (searchPanel.value && selectedMessageId.value === messageId) {
    searchPanel.value.scrollTop = 0
  }
}

async function backToResults() {
  const messageId = selectedMessageId.value
  selectedMessageId.value = null
  await nextTick()
  const panel = searchPanel.value
  if (panel && selectedMessageId.value === null) {
    const position = resultsScrollPosition
    if (position) {
      panel.scrollTop = position.top
      if (position.anchorId !== undefined && position.anchorOffset !== undefined) {
        const anchor = panel.querySelector(`[data-search-result-id="${position.anchorId}"]`)
        if (anchor) {
          panel.scrollTop += anchor.getBoundingClientRect().top - panel.getBoundingClientRect().top - position.anchorOffset
        }
      }
    }
    const focusTarget = panel.querySelector<HTMLButtonElement>(`[data-search-result-id="${messageId}"]`) ?? searchField.value
    focusTarget?.focus({ preventScroll: true })
  }
}

function retry() {
  if (state.value.status === 'error' && state.value.query !== undefined) {
    void search(state.value.query)
  }
}

onMounted(() => searchField.value?.focus())
watch([() => props.deletionRevision, () => props.editingRevision], ([, editing], [, previousEditing]) => {
  requestResultsReconciliation(editing !== previousEditing ? 'refresh' : 'deletion')
})
onUnmounted(() => activeRequest?.abort())
</script>

<template>
  <section
    ref="searchPanel"
    id="conversation-message-search"
    class="message-search"
    aria-labelledby="message-search-title"
    @keydown.esc.stop="emit('close')"
  >
    <h3 id="message-search-title">Поиск сообщений</h3>
    <form class="message-search-form" @submit.prevent="search(query)">
      <label class="field-label" for="message-search-query">Текст сообщения</label>
      <input id="message-search-query" ref="searchField" v-model="query" class="field" type="search" />
      <button class="button button--primary" type="submit">Найти</button>
    </form>

    <p v-if="state.status === 'loading'" role="status">Ищем сообщения…</p>
    <template v-else-if="state.status === 'error'">
      <p role="alert">{{ state.message }}</p>
      <button v-if="state.query !== undefined" class="button" type="button" @click="retry">Повторить</button>
    </template>
    <template v-else-if="state.status === 'ready'">
      <div v-show="selectedMessageId === null" class="search-results-view">
        <p class="search-result-query">Результаты по запросу «{{ state.query }}»</p>
        <p v-if="state.page.messages.length === 0" role="status">Сообщения не найдены.</p>
        <ul v-else class="message-search-results">
          <li v-for="message in state.page.messages" :key="message.id">
            <button
              class="button search-result-button"
              type="button"
              :data-search-result-id="message.id"
              @click="openContext(message.id)"
            >
              <span class="search-result-meta">
                <span class="search-result-author">{{ message.sender_username || `Пользователь ${message.sender_user_id}` }}</span>
                <span class="message-timestamp">
                  <MessageEditedIndicator v-if="message.kind === 'sent' && message.edited_at" />
                  <time :datetime="message.created_at">{{ messageDateTime.format(new Date(message.created_at)) }}</time>
                </span>
              </span>
              <span
                v-if="message.kind === 'sent' && (message.file?.mime_type === 'image/jpeg' || message.file?.mime_type === 'image/png')"
                class="search-result-file"
              >Фото</span>
              <span class="search-result-text">
                <template v-for="(part, index) in highlightParts(message.text, state.query)" :key="index">
                  <mark v-if="index % 2 !== 0">{{ part }}</mark>
                  <span v-else>{{ part }}</span>
                </template>
              </span>
            </button>
          </li>
        </ul>
        <p v-if="moreFailed" role="alert">Не удалось загрузить следующие результаты.</p>
        <div v-if="reconciliationFailed">
          <p role="alert">Не удалось обновить результаты поиска.</p>
          <button class="button" type="button" @click="reconcileResults">Повторить обновление</button>
        </div>
        <button
          v-if="state.page.next_cursor !== null"
          class="button message-search-more"
          type="button"
          :disabled="loadingMore || checkingResults || (reconciliationFailed && reconciliationRequested === 'refresh')"
          @click="loadMore"
        >{{ loadingMore ? 'Загружаем…' : moreFailed ? 'Повторить' : 'Загрузить ещё' }}</button>
      </div>
      <ConversationMessageContext
        v-if="selectedMessageId !== null"
        :key="selectedMessageId"
        :conversation-id="conversationId"
        :message-id="selectedMessageId"
        :deletion-revision="deletionRevision"
        :editing-revision="editingRevision"
        @back="backToResults"
        @message-unavailable="removeUnavailableResults([$event])"
        @session-expired="emit('session-expired')"
      />
    </template>
  </section>
</template>

<style scoped>
.message-search {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 0.75rem;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: clamp(0.75rem, 2.5vw, 1.5rem);
}

.message-search h3,
.message-search p {
  margin: 0;
}

.message-search-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: end;
  gap: 0.5rem;
}

.message-search-form label {
  grid-column: 1 / -1;
}

.message-search-results {
  display: grid;
  gap: 0.5rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.search-results-view {
  display: grid;
  gap: 0.75rem;
  min-width: 0;
}

.search-result-button {
  width: 100%;
  padding: 0.625rem;
  color: var(--color-text);
  text-align: start;
  overflow-wrap: anywhere;
}

.search-result-meta {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: baseline;
  gap: 0.25rem 0.75rem;
  margin-block-end: 0.25rem;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.search-result-author {
  font-weight: 600;
  color: var(--color-accent-strong);
}

.search-result-file {
  display: block;
  color: var(--color-text-muted);
  font-size: 0.875rem;
}

.search-result-text {
  display: block;
  white-space: pre-wrap;
}

.search-result-text mark {
  background: #f7e6a2;
  color: inherit;
}

.search-result-query {
  overflow-wrap: anywhere;
  color: var(--color-text-muted);
  font-size: 0.875rem;
}
</style>
