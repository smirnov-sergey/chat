<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import ConversationMessageSearch from './ConversationMessageSearch.vue'
import GroupMessageReaders from '../groups/GroupMessageReaders.vue'
import MessageDeletionDialog from './MessageDeletionDialog.vue'
import MessageEditedIndicator from './MessageEditedIndicator.vue'
import MessageEditingDialog from './MessageEditingDialog.vue'
import MessageFilePicker from './MessageFilePicker.vue'
import MessageImage from './MessageImage.vue'
import MessageReadReceipt from './MessageReadReceipt.vue'
import type { ConversationSummary } from './api'
import { getMessagesForDisplay } from './messageDisplay'
import { useConversationHistory } from './useConversationHistory'
import { useMessageSend } from './useMessageSend'
import { useReadMarker } from './useReadMarker'
import {
  deleteConversationMessage,
  editConversationMessage,
  type ConversationMessage,
  type MessageDeletionScope,
} from './messagesApi'

const messageDate = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'long' })
const messageTime = new Intl.DateTimeFormat('ru-RU', { hour: '2-digit', minute: '2-digit' })

const props = defineProps<{
  conversationId: number
  conversationType: ConversationSummary['type']
  currentUserId: number
  currentUsername: string
  firstUnreadMessageId?: number
  peerLastReadMessageId?: number
  groupMaxReadMessageId?: number
  listRevision?: number
  title: string
  isVisible: boolean
}>()
const emit = defineEmits<{ 'session-expired': [] }>()
const readMarker = computed(() => props.conversationType === 'group'
  ? props.groupMaxReadMessageId
  : props.peerLastReadMessageId)
const historyBody = useTemplateRef('historyBody')
const searchButton = useTemplateRef('searchButton')
const searchOpen = ref(false)
let searchScrollPosition: { top: number; anchorId?: string; anchorOffset?: number } | undefined
const readersMessageId = ref<number | null>(null)
const deletionMessageId = ref<number | null>(null)
const deletionPending = ref(false)
const deletionError = ref('')
const editingMessage = ref<{ id: number; text: string; hasFile: boolean } | null>(null)
const editingPending = ref(false)
const editingError = ref('')
let editingRequest: AbortController | undefined
const composer = useTemplateRef('composer')
const controller = new AbortController()
const followLatest = ref(true)
const {
  state, openedUnreadMessageId, initialScrollMessageId, newMessages, deletionRevision, editingRevision,
  isLoadingOlder, olderLoadFailed, newLoadFailed, isLoadingNew, isReconcilingHistory, reconciliationFailed, streamStopped,
  getRevision, resetUnreadBoundary, clearInitialScrollMessage, applyLocalDeletion, applyLocalEdit, applyMessageEdits,
  mergeMessages, refreshMessages, reconcileLoadedHistory, load: loadHistory, loadOlder: loadOlderMessages, connectToEvents,
} = useConversationHistory({
  conversationId: props.conversationId,
  currentUserId: props.currentUserId,
  firstUnreadId: () => props.firstUnreadMessageId,
  followLatest,
  onSessionExpired: () => emit('session-expired'),
  captureMessageAnchor,
  captureOlderAnchor,
  onMessagesRemoved,
})
const newMessageCount = computed(() => newMessages.value?.count ?? 0)
const messagesForDisplay = computed(() => {
  if (state.value.status !== 'ready') {
    return []
  }

  return getMessagesForDisplay(state.value.messages, {
    conversationType: props.conversationType,
    currentUserId: props.currentUserId,
    currentUsername: props.currentUsername,
    firstNewId: newMessages.value?.firstId,
    firstUnreadId: openedUnreadMessageId.value,
  })
})
const { draft, selectedFile, hasDraft, isSending, sendError, sendRecovered, send, refreshHistory } = useMessageSend({
  conversationId: props.conversationId,
  currentUserId: props.currentUserId,
  signal: controller.signal,
  canSend: () => state.value.status === 'ready' && !isLoadingOlder.value,
  refreshMessages,
  getRevision,
  applySentMessage,
  reconcileHistory: () => { void reconcileLoadedHistory() },
  removeDeletedMessage: applyLocalDeletion,
  onSessionExpired: () => emit('session-expired'),
})
const isBusy = computed(() => isSending.value || isLoadingOlder.value)
const { readMarkerFailed, scheduleVisibleReadMarker, saveReadMarker, resumeReadMarker } = useReadMarker({
  conversationId: props.conversationId,
  historyBody,
  isVisible: () => props.isVisible && !searchOpen.value,
  onSessionExpired: () => emit('session-expired'),
})

watch(() => props.isVisible, (visible) => {
  if (!visible) {
    readersMessageId.value = null
    deletionMessageId.value = null
    deletionError.value = ''
    if (editingMessage.value !== null) {
      void closeMessageEditing()
    }
    searchOpen.value = false
    searchScrollPosition = undefined
  }
})

async function closeSearch() {
  const position = searchScrollPosition
  searchScrollPosition = undefined
  searchOpen.value = false
  await nextTick()
  if (!props.isVisible || searchOpen.value || controller.signal.aborted) {
    return
  }

  resizeComposer()
  const history = historyBody.value
  if (history && position && !followLatest.value) {
    history.scrollTop = position.top
    if (position.anchorId !== undefined && position.anchorOffset !== undefined) {
      const anchor = history.querySelector(`[data-message-id="${position.anchorId}"]`)
      if (anchor) {
        history.scrollTop += anchor.getBoundingClientRect().top - history.getBoundingClientRect().top - position.anchorOffset
      }
    }
  }
  positionHistory()
  searchButton.value?.focus({ preventScroll: true })
  resumeReadMarker()
}

function toggleSearch() {
  if (searchOpen.value) {
    void closeSearch()
  } else {
    const history = historyBody.value
    if (history) {
      const bounds = history.getBoundingClientRect()
      const anchor = Array.from(history.querySelectorAll<HTMLElement>('[data-message-id]')).find((message) => {
        const rect = message.getBoundingClientRect()
        return rect.height > 0 && rect.bottom > bounds.top && rect.top < bounds.bottom
      })
      searchScrollPosition = {
        top: history.scrollTop,
        anchorId: anchor?.dataset.messageId,
        anchorOffset: anchor ? anchor.getBoundingClientRect().top - bounds.top : undefined,
      }
    }
    readersMessageId.value = null
    searchOpen.value = true
  }
}

function toggleMessageReaders(messageId: number) {
  readersMessageId.value = readersMessageId.value === messageId ? null : messageId
}

async function closeMessageReaders() {
  const messageId = readersMessageId.value
  readersMessageId.value = null
  await nextTick()
  historyBody.value?.querySelector<HTMLButtonElement>(`[data-readers-button="${messageId}"]`)?.focus({ preventScroll: true })
}

function openMessageDeletion(message: ConversationMessage) {
  if (message.kind !== 'sent' || message.sender_user_id !== props.currentUserId || deletionPending.value || editingMessage.value !== null) {
    return
  }
  deletionMessageId.value = message.id
  deletionError.value = ''
}

function openMessageEditing(message: ConversationMessage) {
  if (!props.isVisible || message.kind !== 'sent' || message.sender_user_id !== props.currentUserId ||
    editingMessage.value !== null || deletionMessageId.value !== null || deletionPending.value) {
    return
  }
  editingMessage.value = { id: message.id, text: message.text, hasFile: Boolean(message.file) }
  editingError.value = ''
}

async function closeMessageEditing() {
  const messageId = editingMessage.value?.id
  editingRequest?.abort()
  editingRequest = undefined
  editingMessage.value = null
  editingPending.value = false
  editingError.value = ''
  await nextTick()
  if (props.isVisible && !searchOpen.value && !controller.signal.aborted) {
    const history = historyBody.value
    const button = history?.querySelector<HTMLButtonElement>(`[data-edit-message-id="${messageId}"]`)
    const focusTarget = button ?? history
    focusTarget?.focus({ preventScroll: true })
  }
}

async function confirmMessageEditing(text: string) {
  const message = editingMessage.value
  if (message === null || editingPending.value) {
    return
  }
  const request = new AbortController()
  const revision = getRevision()
  editingRequest = request
  editingPending.value = true
  editingError.value = ''
  try {
    const result = await editConversationMessage(props.conversationId, message.id, text, request.signal)
    if (request.signal.aborted || controller.signal.aborted) {
      return
    }
    switch (result.status) {
      case 'edited': {
        const stale = await applyLocalEdit(result.message, revision)
        if (!request.signal.aborted && !controller.signal.aborted) {
          editingRequest = undefined
          await closeMessageEditing()
        }
        if (stale) {
          void reconcileLoadedHistory()
        }
        break
      }
      case 'session-expired':
        emit('session-expired')
        break
      case 'invalid-message':
        editingError.value = message.hasFile
          ? 'Введите до 4000 символов или оставьте подпись пустой.'
          : 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.'
        break
      case 'not-found':
      case 'forbidden':
        editingError.value = 'Сообщение недоступно для редактирования.'
        break
    }
  } catch {
    if (!request.signal.aborted && !controller.signal.aborted) {
      editingError.value = 'Не удалось подтвердить редактирование. Попробуйте ещё раз.'
    }
  } finally {
    if (editingRequest === request) {
      editingRequest = undefined
      editingPending.value = false
    }
  }
}

function captureMessageAnchor(removedIds?: ReadonlySet<number>) {
  const scroller = historyBody.value
  const anchor = scroller && props.isVisible && !searchOpen.value && !followLatest.value
    ? Array.from(scroller.querySelectorAll<HTMLElement>('[data-message-id]')).find((element) =>
      !removedIds?.has(Number(element.dataset.messageId)) &&
      element.getBoundingClientRect().bottom > scroller.getBoundingClientRect().top)
    : undefined
  const anchorTop = anchor?.getBoundingClientRect().top
  if (!scroller || !anchor || anchorTop === undefined) {
    return
  }
  return () => {
    if (scroller.contains(anchor) && props.isVisible && !searchOpen.value && !followLatest.value && !controller.signal.aborted) {
      scroller.scrollTop += anchor.getBoundingClientRect().top - anchorTop
    }
  }
}

async function closeMessageDeletion() {
  const messageId = deletionMessageId.value
  deletionMessageId.value = null
  deletionError.value = ''
  await nextTick()
  if (props.isVisible && !searchOpen.value && !controller.signal.aborted) {
    const history = historyBody.value
    const button = history?.querySelector<HTMLButtonElement>(`[data-delete-message-id="${messageId}"]`)
    const focusTarget = button ?? history
    focusTarget?.focus({ preventScroll: true })
  }
}

async function confirmMessageDeletion(scope: MessageDeletionScope) {
  const messageId = deletionMessageId.value
  if (messageId === null || deletionPending.value) {
    return
  }

  deletionPending.value = true
  deletionError.value = ''
  try {
    const result = await deleteConversationMessage(props.conversationId, messageId, scope, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    switch (result) {
      case 'deleted': {
        await applyLocalDeletion(messageId)
        break
      }
      case 'session-expired':
        emit('session-expired')
        break
      case 'not-found':
      case 'forbidden':
        deletionError.value = 'Сообщение недоступно для удаления.'
        break
      case 'invalid':
        deletionError.value = 'Не удалось удалить сообщение в выбранном режиме.'
        break
    }
  } catch {
    if (!controller.signal.aborted) {
      deletionError.value = 'Не удалось подтвердить удаление. Попробуйте ещё раз.'
    }
  } finally {
    deletionPending.value = false
  }
}

async function onMessagesRemoved(removedIds: ReadonlySet<number>, remaining: readonly ConversationMessage[]) {
  if (searchScrollPosition?.anchorId && removedIds.has(Number(searchScrollPosition.anchorId))) {
    const anchorId = Number(searchScrollPosition.anchorId)
    const nextAnchor = remaining.find((message) => message.id > anchorId) ?? remaining.at(-1)
    searchScrollPosition.anchorId = nextAnchor ? String(nextAnchor.id) : undefined
  }
  if (readersMessageId.value !== null && removedIds.has(readersMessageId.value)) {
    readersMessageId.value = null
  }
  if (deletionMessageId.value !== null && removedIds.has(deletionMessageId.value)) {
    await closeMessageDeletion()
  } else if (editingMessage.value !== null && removedIds.has(editingMessage.value.id)) {
    await closeMessageEditing()
  } else {
    await nextTick()
  }
}

function updateFollowLatest() {
  const history = historyBody.value
  if (history && props.isVisible && !searchOpen.value) {
    followLatest.value = history.scrollHeight - history.clientHeight - history.scrollTop <= 24
  }
  scheduleVisibleReadMarker()
}

function jumpToLatest() {
  const history = historyBody.value
  if (history) {
    followLatest.value = true
    history.scrollTop = history.scrollHeight
    history.focus({ preventScroll: true })
  }
}

function resizeComposer() {
  const field = composer.value
  if (!field || !props.isVisible || searchOpen.value) {
    return
  }

  const previousHeight = field.offsetHeight
  field.style.height = 'auto'
  if (field.value !== '') {
    const borderHeight = field.offsetHeight - field.clientHeight
    field.style.height = `${field.scrollHeight + borderHeight}px`
  }

  const history = historyBody.value
  if (history && followLatest.value && initialScrollMessageId.value === undefined && field.offsetHeight !== previousHeight) {
    history.scrollTop = history.scrollHeight
  }
  scheduleVisibleReadMarker()
}

watch([composer, draft, () => props.isVisible], resizeComposer, { flush: 'post' })

function positionHistory() {
  const history = historyBody.value
  if (!history || !props.isVisible || searchOpen.value) {
    return
  }
  if (initialScrollMessageId.value !== undefined) {
    const firstUnread = history.querySelector(`[data-unread-message-id="${initialScrollMessageId.value}"]`)
    if (firstUnread) {
      clearInitialScrollMessage()
      history.scrollTop += firstUnread.getBoundingClientRect().top - history.getBoundingClientRect().top - 8
      updateFollowLatest()
      return
    }
  }
  if (followLatest.value && !isLoadingOlder.value) {
    history.scrollTop = history.scrollHeight
  }
}

watch([messagesForDisplay, () => props.isVisible, selectedFile], ([, visible], [, wasVisible]) => {
  if (!visible || searchOpen.value) {
    return
  }
  if (!wasVisible && initialScrollMessageId.value === undefined && state.value.status === 'ready') {
    resetUnreadBoundary()
  }
  positionHistory()
}, { flush: 'post' })

const sendErrors = {
  'invalid-message': 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.',
  'invalid-file': 'Проверьте изображение JPEG или PNG и подпись.',
  'too-large': 'Превышен допустимый размер файла или сообщения.',
  unavailable: 'Переписка недоступна.',
  conflict: 'Идентификатор отправки уже использован для другого сообщения. Повторите отправку.',
  deleted: 'Сообщение уже было отправлено и удалено. Повторная отправка создаст новое сообщение.',
  unconfirmed: 'Не удалось подтвердить отправку. Перед повтором обновите историю.',
}

function load() {
  if (!isSending.value) {
    return loadHistory()
  }
}

watch([messagesForDisplay, () => props.isVisible], scheduleVisibleReadMarker, { flush: 'post' })

function captureOlderAnchor(firstMessageId: number | undefined) {
  const scroller = historyBody.value
  // The author label can move to an older message when the two pages join.
  const firstMessage = scroller?.querySelector(`[data-message-id="${firstMessageId}"]`)
  const firstContent = firstMessage?.querySelector('.message-image, .message-text')
  const previousTop = props.isVisible && !searchOpen.value ? firstContent?.getBoundingClientRect().top : undefined
  if (!scroller || !firstContent || previousTop === undefined) {
    return
  }
  return () => {
    if (props.isVisible && !searchOpen.value && !controller.signal.aborted) {
      scroller.scrollTop += firstContent.getBoundingClientRect().top - previousTop
    }
  }
}

function loadOlder() {
  if (!isSending.value) {
    return loadOlderMessages()
  }
}

function handleEnter(event: KeyboardEvent) {
  if (event.isComposing || event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) {
    return
  }
  event.preventDefault()
  if (!event.repeat) {
    void send()
  }
}

function applySentMessage(message: ConversationMessage, revision: number, recovered: boolean) {
  const needsReconciliation = revision !== getRevision()
  if (!recovered) {
    followLatest.value = true
    mergeMessages([message], revision)
    return needsReconciliation
  }
  return applyMessageEdits([message], revision).then((stale) => needsReconciliation || stale)
}



onMounted(() => {
  window.addEventListener('resize', resizeComposer)
  connectToEvents()
  void load()
})
onUnmounted(() => {
  window.removeEventListener('resize', resizeComposer)
  editingRequest?.abort()
  controller.abort()
})
</script>

<template>
  <section class="conversation-history" aria-labelledby="conversation-history-title">
    <header class="conversation-heading">
      <slot name="back" />
      <h2 id="conversation-history-title">{{ title }}</h2>
      <button
        ref="searchButton"
        class="button conversation-search-toggle"
        type="button"
        :aria-expanded="searchOpen"
        :aria-controls="searchOpen ? 'conversation-message-search' : undefined"
        @click="toggleSearch"
      >{{ searchOpen ? 'Закрыть поиск' : 'Поиск' }}</button>
    </header>
    <ConversationMessageSearch
      v-if="searchOpen"
      :conversation-id="conversationId"
      :deletion-revision="deletionRevision"
      :editing-revision="editingRevision"
      @close="closeSearch"
      @session-expired="emit('session-expired')"
    />
    <div
      v-show="!searchOpen"
      ref="historyBody"
      class="history-body"
      role="region"
      aria-label="История сообщений"
      tabindex="0"
      @scroll="updateFollowLatest"
    >
      <div v-if="streamStopped">
        <p role="status">Поток новых сообщений закрыт.</p>
        <button class="button" type="button" @click="connectToEvents">Подключиться снова</button>
      </div>
      <p v-if="state.status === 'loading'" role="status">Загружаем сообщения…</p>
      <div v-else-if="state.status === 'error'">
        <p role="alert">Не удалось загрузить сообщения.</p>
        <button class="button" type="button" @click="load">Повторить</button>
      </div>
      <template v-else-if="state.status === 'ready'">
        <button
          v-if="state.nextCursor !== null"
          class="button load-older-messages"
          type="button"
          :disabled="isBusy"
          @click="loadOlder"
        >
          {{ isLoadingOlder ? 'Загружаем…' : 'Загрузить более ранние сообщения' }}
        </button>
        <p v-if="olderLoadFailed" role="alert">Не удалось загрузить более ранние сообщения.</p>
        <p v-if="newLoadFailed" role="alert">Не удалось загрузить новые сообщения.</p>
        <p v-if="reconciliationFailed" role="alert">Не удалось обновить историю. Попробуйте ещё раз.</p>
        <div v-if="readMarkerFailed">
          <p role="alert">Не удалось отметить переписку прочитанной.</p>
          <button class="button" type="button" @click="saveReadMarker">Повторить отметку чтения</button>
        </div>
        <ul v-if="state.messages.length" class="message-list">
          <template
            v-for="{ message, date, day, startsDay, startsNewMessages, startsUnreadMessages, author, continuesSeries, hasNextInSeries } in messagesForDisplay"
            :key="message.id"
          >
            <li v-if="startsDay" class="message-day">
              <time :datetime="day">{{ messageDate.format(date) }}</time>
            </li>
            <li
              v-if="startsUnreadMessages"
              class="message-divider unread-messages-divider"
              :data-unread-message-id="message.id"
            >
              Непрочитанные сообщения
            </li>
            <li v-else-if="startsNewMessages" class="message-divider new-messages-divider">Новые сообщения</li>
            <li
              class="message"
              :data-message-id="message.id"
              :data-readable-message-id="message.kind === 'sent' && message.sender_user_id !== currentUserId ? message.id : undefined"
              :class="{
                'message-outgoing': message.kind === 'sent' && message.sender_user_id === currentUserId,
                'message-system': message.kind !== 'sent',
                'message-continuation': continuesSeries,
                'message-continues': hasNextInSeries,
              }"
            >
              <div class="message-bubble">
                <p v-if="author" class="message-author">
                  {{ author }}
                </p>
                <MessageImage
                  v-if="message.kind === 'sent' && message.file"
                  :conversation-id="message.conversation_id"
                  :message-id="message.id"
                  :file="message.file"
                />
                <p v-if="message.text !== ''" class="message-text">{{ message.text }}</p>
                <div v-if="message.kind === 'sent'" class="message-meta">
                  <span class="message-timestamp">
                    <MessageEditedIndicator v-if="message.edited_at" />
                    <time :datetime="message.created_at">{{ messageTime.format(date) }}</time>
                  </span>
                  <button
                    v-if="conversationType === 'group' && message.sender_user_id === currentUserId"
                    class="button message-readers-button"
                    type="button"
                    :data-readers-button="message.id"
                    :aria-label="`${readMarker !== undefined && message.id <= readMarker ? 'Прочитано' : 'Отправлено'}. ${readersMessageId === message.id ? 'Скрыть' : 'Показать'} список прочитавших`"
                    :aria-expanded="readersMessageId === message.id"
                    :aria-controls="readersMessageId === message.id ? `message-readers-${message.id}` : undefined"
                    @click="toggleMessageReaders(message.id)"
                    @keydown.esc.stop="closeMessageReaders"
                  >
                    <MessageReadReceipt :read="readMarker !== undefined && message.id <= readMarker" />
                  </button>
                  <MessageReadReceipt
                    v-else-if="conversationType === 'direct' && message.sender_user_id === currentUserId"
                    :read="readMarker !== undefined && message.id <= readMarker"
                  />
                  <button
                    v-if="message.sender_user_id === currentUserId"
                    class="button message-edit-button"
                    type="button"
                    :data-edit-message-id="message.id"
                    aria-label="Редактировать сообщение"
                    aria-haspopup="dialog"
                    :disabled="deletionPending || editingPending"
                    @click="openMessageEditing(message)"
                  >Редактировать</button>
                  <button
                    v-if="message.sender_user_id === currentUserId"
                    class="button message-delete-button"
                    type="button"
                    :data-delete-message-id="message.id"
                    aria-label="Удалить сообщение"
                    aria-haspopup="dialog"
                    :disabled="deletionPending || editingPending"
                    @click="openMessageDeletion(message)"
                  >Удалить</button>
                </div>
                <GroupMessageReaders
                  v-if="readersMessageId === message.id"
                  :key="message.id"
                  :conversation-id="conversationId"
                  :message-id="message.id"
                  :list-revision="listRevision"
                  @close="closeMessageReaders"
                  @session-expired="emit('session-expired')"
                />
              </div>
            </li>
          </template>
        </ul>
        <p v-else class="history-empty" role="status">В этой переписке пока нет сообщений.</p>
      </template>
    </div>
    <template v-if="state.status === 'ready'">
      <form v-show="!searchOpen" @submit.prevent="send">
        <button
          v-if="!followLatest && state.messages.length"
          class="button jump-to-latest"
          type="button"
          :aria-label="newMessageCount ? `К последним сообщениям. Новых сообщений — ${newMessageCount}` : undefined"
          @click="jumpToLatest"
        >
          К последним сообщениям
          <span v-if="newMessageCount" class="new-message-count" aria-hidden="true">{{ newMessageCount }}</span>
        </button>
        <MessageFilePicker
          v-model:file="selectedFile"
          class="composer-file-picker"
          :disabled="isSending"
        />
        <label class="field-label" for="message-draft">{{ selectedFile ? 'Подпись (необязательно)' : 'Сообщение' }}</label>
        <textarea
          id="message-draft"
          ref="composer"
          v-model="draft"
          class="field"
          :placeholder="selectedFile ? 'Добавить подпись…' : 'Написать сообщение…'"
          rows="1"
          :disabled="isSending"
          @keydown.enter="handleEnter"
          :required="selectedFile === null"
        ></textarea>
        <button class="button button--primary" type="submit" :disabled="isBusy || !hasDraft">
          {{ isSending ? 'Отправляем…' : 'Отправить' }}
        </button>
        <p v-if="sendError" role="alert">{{ sendErrors[sendError] }}</p>
        <button
          v-if="sendError === 'unconfirmed' || sendRecovered || newLoadFailed || reconciliationFailed"
          class="button refresh-history-button"
          type="button"
          :disabled="isLoadingNew || isReconcilingHistory || isSending"
          @click="refreshHistory"
        >
          Обновить историю
        </button>
      </form>
    </template>
    <MessageDeletionDialog
      v-if="deletionMessageId !== null"
      :conversation-type="conversationType"
      :pending="deletionPending"
      :error="deletionError"
      @confirm="confirmMessageDeletion"
      @cancel="closeMessageDeletion"
    />
    <MessageEditingDialog
      v-if="editingMessage !== null"
      :initial-text="editingMessage.text"
      :has-file="editingMessage.hasFile"
      :pending="editingPending"
      :error="editingError"
      @confirm="confirmMessageEditing"
      @cancel="closeMessageEditing"
    />
  </section>
</template>

<style scoped>
.conversation-history {
  display: flex;
  flex-direction: column;
  min-width: 0;
  block-size: min(42rem, 75dvh);
  box-sizing: border-box;
  overflow: hidden;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: var(--color-surface);
  color: var(--color-text);
}

.conversation-heading {
  display: flex;
  flex: none;
  align-items: center;
  gap: 0.75rem;
  padding: 1rem 1.25rem;
  border-block-end: 1px solid var(--color-border);
}

.conversation-heading h2 {
  min-width: 0;
  margin: 0;
  font-size: 1.125rem;
  line-height: 1.3;
}

.conversation-search-toggle {
  flex: none;
  margin-inline-start: auto;
}

.history-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.75rem;
  min-width: 0;
  min-block-size: 0;
  overflow-y: auto;
  overscroll-behavior-y: contain;
  overflow-anchor: none;
  padding: clamp(0.75rem, 2.5vw, 1.5rem);
  background-color: #edf2ef;
  background-image: radial-gradient(#d0dbd5 1px, transparent 1px);
  background-size: 20px 20px;
}

.history-body p {
  margin: 0;
}

.history-body:focus-visible {
  outline: 2px solid var(--color-accent);
  outline-offset: -2px;
}

.history-body .history-empty {
  align-self: center;
  margin-block: auto;
  padding: 0.375rem 0.875rem;
  border-radius: 0.75rem;
  background: #e2ebe6;
  color: #38564a;
  text-align: center;
}

.message-list {
  --message-joined-radius: 0.125rem;
  display: grid;
  align-self: stretch;
  margin: auto 0 0;
  padding: 0;
  list-style: none;
}

.message {
  display: flex;
  min-width: 0;
}

.message-list > li + li {
  margin-block-start: 0.625rem;
}

.message + .message-continuation {
  margin-block-start: 0.25rem;
}

.message-day {
  justify-self: center;
  padding: 0.125rem 0.625rem;
  border-radius: 0.75rem;
  background: #e2ebe6;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
  font-weight: 600;
}

.message-divider {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--color-accent-strong);
  font-size: 0.8125rem;
  font-weight: 600;
}

.message-divider::before,
.message-divider::after {
  flex: 1;
  block-size: 1px;
  background: currentColor;
  content: '';
}

.message-bubble {
  min-width: 0;
  max-width: min(86%, 34rem);
  padding: 0.5rem 0.75rem 0.375rem;
  border: 1px solid var(--color-border);
  border-radius: 0.875rem 0.875rem 0.875rem 0.25rem;
  background: var(--color-surface);
}

.message-text {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.message-image + .message-text {
  margin-block-start: 0.25rem;
}

.message-bubble .message-author {
  margin-block-end: 0.125rem;
  color: var(--color-accent-strong);
  font-size: 0.8125rem;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.message time {
  display: block;
  color: var(--color-text-muted);
  font-size: 0.75rem;
  text-align: end;
}

.message-meta {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 0.25rem;
}

.message-edit-button,
.message-delete-button {
  min-block-size: 1.5rem;
  padding: 0.125rem 0.25rem;
  border-color: transparent;
  background: transparent;
  font-size: 0.75rem;
}

.message-delete-button {
  color: var(--color-danger);
}

.message-readers-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-inline-size: 2rem;
  min-block-size: 1.5rem;
  padding: 0.125rem;
  border-color: transparent;
  background: transparent;
}

.message-outgoing {
  justify-content: flex-end;
}

.message-outgoing .message-bubble {
  border-color: #b6d2c3;
  border-end-start-radius: 0.875rem;
  border-end-end-radius: 0.25rem;
  background: #d7ecdf;
}

.message-continuation:not(.message-outgoing) .message-bubble {
  border-start-start-radius: var(--message-joined-radius);
}

.message-continues:not(.message-outgoing) .message-bubble {
  border-end-start-radius: var(--message-joined-radius);
}

.message-outgoing.message-continuation .message-bubble {
  border-start-end-radius: var(--message-joined-radius);
}

.message-outgoing.message-continues .message-bubble {
  border-end-end-radius: var(--message-joined-radius);
}

.message-system {
  justify-content: center;
}

.message-system .message-bubble {
  padding-block: 0.375rem;
  border: 0;
  border-radius: 0.75rem;
  background: #e2ebe6;
  color: #38564a;
  font-size: 0.875rem;
  text-align: center;
}

form {
  position: relative;
  display: grid;
  flex: none;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: end;
  gap: 0.625rem;
  padding: 0.75rem;
  border-block-start: 1px solid var(--color-border);
}

.field-label {
  grid-column: 1 / -1;
  color: #38564a;
}

.composer-file-picker {
  grid-column: 1 / -1;
}

form p,
form button[type='button'] {
  grid-column: 1 / -1;
}

form p {
  margin: 0;
}

textarea {
  max-block-size: min(10rem, 25dvh);
  overflow-y: auto;
  resize: none;
}

form .button {
  justify-self: start;
}

form .jump-to-latest {
  position: absolute;
  z-index: 1;
  inset-inline-end: 0.75rem;
  inset-block-end: calc(100% + 0.5rem);
  max-width: calc(100% - 1.5rem);
  box-shadow: 0 0.125rem 0.5rem #23332d26;
}

.new-message-count {
  display: inline-block;
  min-inline-size: 1.5rem;
  margin-inline-start: 0.375rem;
  padding-inline: 0.375rem;
  border-radius: 0.75rem;
  background: var(--color-accent);
  color: var(--color-on-action);
  font-size: 0.8125rem;
  font-weight: 600;
  text-align: center;
}

form .button--primary {
  min-height: 2.75rem;
  padding: 0.5rem 0.75rem;
  font-weight: 600;
}

@media (max-width: 760px) {
  .conversation-history {
    block-size: 70dvh;
  }

  .conversation-heading {
    gap: 0.5rem;
    padding: 0.5rem 0.625rem;
  }

  .conversation-heading h2 {
    display: -webkit-box;
    overflow: hidden;
    overflow-wrap: anywhere;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
  }

  .message-bubble {
    box-sizing: border-box;
    max-width: 92%;
  }

  .message-readers-button,
  .message-edit-button,
  .message-delete-button {
    min-inline-size: 2.75rem;
    min-block-size: 2.75rem;
  }

  form {
    gap: 0.5rem;
    padding: 0.5rem 0.625rem;
    padding-block-end: max(0.5rem, env(safe-area-inset-bottom));
    background: var(--color-surface);
  }

  .field-label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
}
</style>
