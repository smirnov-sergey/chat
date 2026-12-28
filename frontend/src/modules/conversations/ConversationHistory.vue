<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { getCurrentUser } from '../auth/api'
import ConversationMessageSearch from './ConversationMessageSearch.vue'
import GroupMessageReaders from '../groups/GroupMessageReaders.vue'
import MessageDeletionDialog from './MessageDeletionDialog.vue'
import MessageEditedIndicator from './MessageEditedIndicator.vue'
import MessageEditingDialog from './MessageEditingDialog.vue'
import MessageFilePicker from './MessageFilePicker.vue'
import MessageImage from './MessageImage.vue'
import MessageReadReceipt from './MessageReadReceipt.vue'
import type { ConversationSummary } from './api'
import {
  advanceConversationReadMarker,
  deleteConversationMessage,
  editConversationMessage,
  reconcileConversationMessages,
  listConversationMessages,
  openConversationEvents,
  sendConversationMessage,
  type ConversationMessage,
  type MessageDeletionScope,
  type MessageHistoryCursor,
} from './messagesApi'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[]; nextCursor: number | null }
type SendAttempt = { text: string; file: File | null; clientMessageId: string }

const messageDate = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'long' })
const messageTime = new Intl.DateTimeFormat('ru-RU', { hour: '2-digit', minute: '2-digit' })

function localDay(date: Date) {
  const year = String(date.getFullYear()).padStart(4, '0')
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

function belongsToSameSeries(message: ConversationMessage, neighbor?: ConversationMessage) {
  return message.kind === 'sent' && neighbor?.kind === 'sent' &&
    neighbor.sender_user_id === message.sender_user_id
}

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
const deletionRevision = ref(0)
const editingRevision = ref(0)
let searchScrollPosition: { top: number; anchorId?: string; anchorOffset?: number } | undefined
const readersMessageId = ref<number | null>(null)
const deletionMessageId = ref<number | null>(null)
const deletionPending = ref(false)
const deletionError = ref('')
const editingMessage = ref<{ id: number; text: string; hasFile: boolean } | null>(null)
const editingPending = ref(false)
const editingError = ref('')
let editingRequest: AbortController | undefined
const editedMessageRevisions = new Map<number, number>()
const deletedMessageIds = new Set<number>()
const composer = useTemplateRef('composer')
const state = ref<HistoryState>({ status: 'loading' })
const openedUnreadMessageId = ref<number>()
const newMessages = ref<{ firstId: number; count: number } | null>(null)
const newMessageCount = computed(() => newMessages.value?.count ?? 0)
const messagesForDisplay = computed(() => {
  if (state.value.status !== 'ready') {
    return []
  }

  const messages = state.value.messages.map((message) => {
    const date = new Date(message.created_at)
    return { message, date, day: localDay(date) }
  })
  const isPersonal = props.conversationType === 'personal'
  const firstNewId = newMessages.value?.firstId
  const firstUnreadId = openedUnreadMessageId.value
  let authorShown = false
  return messages.map(({ message, date, day }, index) => {
    const previous = messages[index - 1]
    const next = messages[index + 1]
    const startsDay = previous?.day !== day
    const startsNewMessages = message.id === firstNewId
    const startsUnreadMessages = message.id === firstUnreadId
    const continuesSeries = !isPersonal && !startsDay && !startsNewMessages && !startsUnreadMessages &&
      belongsToSameSeries(message, previous?.message)
    const hasNextInSeries = !isPersonal && next?.day === day &&
      next.message.id !== firstNewId && next.message.id !== firstUnreadId &&
      belongsToSameSeries(message, next.message)
    if (!continuesSeries) {
      authorShown = false
    }
    const author = !isPersonal && message.kind === 'sent' && !authorShown
      ? message.sender_username || (message.sender_user_id === props.currentUserId ? props.currentUsername : undefined)
      : undefined
    authorShown ||= Boolean(author)
    return { message, date, day, startsDay, startsNewMessages, startsUnreadMessages, author, continuesSeries, hasNextInSeries }
  })
})
const controller = new AbortController()
const draft = ref('')
const selectedFile = shallowRef<File | null>(null)
const hasDraft = computed(() => draft.value !== '' || selectedFile.value !== null)
const pendingAction = ref<'sending' | 'loading-older' | null>(null)
const olderLoadFailed = ref(false)
const newLoadFailed = ref(false)
const isLoadingNew = ref(false)
const isReconcilingHistory = ref(false)
const reconciliationFailed = ref(false)
const streamStopped = ref(false)
const sendError = ref<'invalid-message' | 'invalid-file' | 'too-large' | 'unavailable' | 'conflict' | 'deleted' | 'unconfirmed' | null>(null)
const sendRecovered = ref(false)
let unconfirmedSend: SendAttempt | null = null
let events: EventSource | null = null
// Only history reads advance this cursor. A send can return a higher ID before earlier messages arrive.
const lastHistoryId = ref(0)
let latestIdAtOpen = 0
let initialScrollMessageId: number | undefined
const isPageVisible = ref(document.visibilityState !== 'hidden')
const readMarkerFailed = ref(false)
let confirmedReadId = 0
let visibleReadId = 0
let readFrame: number | undefined
let savingReadMarker = false
let newMessagesRequested = false
let reconciliationRequested = false
let reconcileAfterOpen = false
let reconciliationTask: Promise<boolean | undefined> | undefined
let reconciliationRevision = 0
let checkingSession = false
const followLatest = ref(true)

watch(followLatest, (followsLatest) => {
  if (followsLatest) {
    newMessages.value = null
  }
}, { flush: 'sync' })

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
  scheduleVisibleReadMarker()
  if (!readMarkerFailed.value && visibleReadId > confirmedReadId) {
    void saveReadMarker()
  }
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
  const revision = reconciliationRevision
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
        editingRevision.value++
        const stale = await applyMessageEdits([result.message], revision)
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

function messageContentChanged(current: ConversationMessage, updated: ConversationMessage) {
  return current.text !== updated.text || current.edited_at !== updated.edited_at || current.file?.id !== updated.file?.id
}

async function applyMessageEdits(messages: ConversationMessage[], revision: number) {
  const history = state.value
  if (history.status !== 'ready') {
    return false
  }
  const updates = new Map(messages.map((message) => [message.id, message]))
  let changed = false
  let stale = false
  const updatedMessages = history.messages.map((message) => {
    const updated = updates.get(message.id)
    if (!updated || !messageContentChanged(message, updated)) {
      return message
    }
    if (revision < (editedMessageRevisions.get(message.id) ?? 0)) {
      stale = true
      return message
    }
    changed = true
    editedMessageRevisions.set(message.id, ++reconciliationRevision)
    return updated
  })
  if (!changed) {
    return stale
  }

  const scroller = historyBody.value
  const anchor = scroller && props.isVisible && !searchOpen.value && !followLatest.value
    ? Array.from(scroller.querySelectorAll<HTMLElement>('[data-message-id]')).find((element) =>
      element.getBoundingClientRect().bottom > scroller.getBoundingClientRect().top)
    : undefined
  const anchorTop = anchor?.getBoundingClientRect().top
  state.value = { ...history, messages: updatedMessages }
  await nextTick()
  if (scroller && anchor && anchorTop !== undefined && scroller.contains(anchor) &&
    props.isVisible && !searchOpen.value && !followLatest.value && !controller.signal.aborted) {
    scroller.scrollTop += anchor.getBoundingClientRect().top - anchorTop
  }
  return stale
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
        await removeDeletedMessages([messageId])
        deletionRevision.value++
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

async function removeDeletedMessages(messageIds: number[]) {
  if (messageIds.length === 0) {
    return
  }
  const removedIds = new Set(messageIds)
  // A history request started before deletion may still return a deleted message.
  for (const id of removedIds) {
    deletedMessageIds.add(id)
    editedMessageRevisions.delete(id)
  }
  const history = state.value
  if (history.status !== 'ready') {
    return
  }

  const remaining = history.messages.filter((message) => !removedIds.has(message.id))
  if (remaining.length === history.messages.length) {
    return
  }

  const scroller = historyBody.value
  const anchor = scroller && props.isVisible && !searchOpen.value && !followLatest.value
    ? Array.from(scroller.querySelectorAll<HTMLElement>('[data-message-id]')).find((element) =>
      !removedIds.has(Number(element.dataset.messageId)) &&
      element.getBoundingClientRect().bottom > scroller.getBoundingClientRect().top)
    : undefined
  const anchorTop = anchor?.getBoundingClientRect().top

  const firstUnreadId = openedUnreadMessageId.value
  if (firstUnreadId !== undefined && removedIds.has(firstUnreadId)) {
    const nextUnreadId = remaining.find((message) => message.id > firstUnreadId &&
      message.kind === 'sent' && message.sender_user_id !== props.currentUserId)?.id
    openedUnreadMessageId.value = nextUnreadId
    if (initialScrollMessageId === firstUnreadId) {
      initialScrollMessageId = nextUnreadId
    }
  }
  const firstNewId = newMessages.value?.firstId
  if (firstNewId !== undefined) {
    const remainingNew = remaining.filter((message) => message.id >= firstNewId &&
      message.kind === 'sent' && message.sender_user_id !== props.currentUserId)
    newMessages.value = remainingNew.length > 0
      ? { firstId: remainingNew[0].id, count: remainingNew.length }
      : null
  }
  if (searchScrollPosition?.anchorId && removedIds.has(Number(searchScrollPosition.anchorId))) {
    const anchorId = Number(searchScrollPosition.anchorId)
    const nextAnchor = remaining.find((message) => message.id > anchorId) ?? remaining.at(-1)
    searchScrollPosition.anchorId = nextAnchor ? String(nextAnchor.id) : undefined
  }
  if (readersMessageId.value !== null && removedIds.has(readersMessageId.value)) {
    readersMessageId.value = null
  }

  state.value = { ...history, messages: remaining }
  if (deletionMessageId.value !== null && removedIds.has(deletionMessageId.value)) {
    await closeMessageDeletion()
  } else if (editingMessage.value !== null && removedIds.has(editingMessage.value.id)) {
    await closeMessageEditing()
  } else {
    await nextTick()
  }

  if (scroller && anchor && anchorTop !== undefined && scroller.contains(anchor) &&
    props.isVisible && !searchOpen.value && !followLatest.value && !controller.signal.aborted) {
    scroller.scrollTop += anchor.getBoundingClientRect().top - anchorTop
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
  if (history && followLatest.value && initialScrollMessageId === undefined && field.offsetHeight !== previousHeight) {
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
  if (initialScrollMessageId !== undefined) {
    const firstUnread = history.querySelector(`[data-unread-message-id="${initialScrollMessageId}"]`)
    if (firstUnread) {
      initialScrollMessageId = undefined
      history.scrollTop += firstUnread.getBoundingClientRect().top - history.getBoundingClientRect().top - 8
      updateFollowLatest()
      return
    }
  }
  if (followLatest.value && pendingAction.value !== 'loading-older') {
    history.scrollTop = history.scrollHeight
  }
}

watch([messagesForDisplay, () => props.isVisible, selectedFile], ([, visible], [, wasVisible]) => {
  if (!visible || searchOpen.value) {
    return
  }
  if (!wasVisible && initialScrollMessageId === undefined && state.value.status === 'ready') {
    initialScrollMessageId = props.firstUnreadMessageId
    openedUnreadMessageId.value = initialScrollMessageId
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
  const firstUnreadId = props.firstUnreadMessageId
  initialScrollMessageId = undefined
  openedUnreadMessageId.value = undefined
  try {
    const page = await requestPage()
    if (page !== null) {
      latestIdAtOpen = page.messages[0]?.id ?? 0
      let messages = [...page.messages].reverse()
      let olderCursor = page.next_cursor
      let needsCatchUp = false
      if (firstUnreadId !== undefined && firstUnreadId <= latestIdAtOpen &&
        !messages.some((message) => message.id === firstUnreadId)) {
        const unreadPage = await requestPage({ after_id: firstUnreadId - 1 })
        if (unreadPage === null) {
          return
        }
        if (unreadPage.messages[0]?.id === firstUnreadId) {
          messages = unreadPage.messages
          olderCursor = firstUnreadId
          needsCatchUp = unreadPage.next_cursor !== null
        }
      }
      if (messages.some((message) => message.id === firstUnreadId)) {
        initialScrollMessageId = firstUnreadId
        openedUnreadMessageId.value = firstUnreadId
      }
      lastHistoryId.value = messages.at(-1)?.id ?? 0
      state.value = { status: 'ready', messages, nextCursor: olderCursor }
      if (newMessagesRequested || needsCatchUp) {
        if (await loadNewMessages() === false) {
          return
        }
      }
      if (reconciliationRequested && !isReconcilingHistory.value) {
        void reconcileLoadedHistory()
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

function mergeMessages(messages: ConversationMessage[], revision: number) {
  const history = state.value
  if (history.status !== 'ready' || messages.length === 0) {
    return
  }

  const byId = new Map(history.messages.map((message) => [message.id, message]))
  let pendingNewMessages = newMessages.value
  for (const message of messages) {
    if (deletedMessageIds.has(message.id)) {
      continue
    }
    // A request started before a confirmed edit may still contain the original text.
    if (revision < (editedMessageRevisions.get(message.id) ?? 0)) {
      continue
    }
    const current = byId.get(message.id)
    if (current && messageContentChanged(current, message)) {
      editedMessageRevisions.set(message.id, ++reconciliationRevision)
    }
    if (!followLatest.value && message.id > latestIdAtOpen && message.kind === 'sent' &&
      message.sender_user_id !== props.currentUserId && !byId.has(message.id)) {
      pendingNewMessages = {
        firstId: Math.min(pendingNewMessages?.firstId ?? message.id, message.id),
        count: (pendingNewMessages?.count ?? 0) + 1,
      }
    }
    byId.set(message.id, message)
  }
  newMessages.value = pendingNewMessages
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
      const revision = reconciliationRevision
      const page = await requestPage({ after_id: lastHistoryId.value })
      if (page === null) {
        reconcileAfterOpen = false
        return false
      }

      if (page.next_cursor !== null && page.next_cursor <= lastHistoryId.value) {
        throw new Error('Message history cursor did not advance')
      }
      lastHistoryId.value = page.next_cursor ?? page.messages.at(-1)?.id ?? lastHistoryId.value
      const needsReconciliation = page.messages.length > 0 && revision !== reconciliationRevision
      mergeMessages(page.messages, revision)
      if (needsReconciliation) {
        void reconcileLoadedHistory()
      }

      if (page.next_cursor !== null) {
        newMessagesRequested = true
      }
    }
    return true
  } catch {
    if (!controller.signal.aborted) {
      newLoadFailed.value = true
    }
  } finally {
    isLoadingNew.value = false
    if (reconcileAfterOpen) {
      reconcileAfterOpen = false
      void reconcileLoadedHistory()
    }
  }
}

function reconcileLoadedHistory() {
  reconciliationRequested = true
  if (state.value.status !== 'ready' || controller.signal.aborted) {
    return
  }
  if (reconciliationTask) {
    return reconciliationTask
  }

  isReconcilingHistory.value = true
  reconciliationFailed.value = false
  reconciliationTask = runHistoryReconciliation()
  return reconciliationTask
}

async function runHistoryReconciliation() {
  try {
    while (reconciliationRequested) {
      reconciliationRequested = false
      const history = state.value
      if (history.status !== 'ready') {
        return
      }
      const revision = ++reconciliationRevision
      const checkedIds = new Set(history.messages.map((message) => message.id))
      const result = await reconcileConversationMessages(props.conversationId, [...checkedIds], controller.signal)
      if (controller.signal.aborted) {
        return
      }
      if (result === null) {
        emit('session-expired')
        return
      }
      await removeDeletedMessages(result.deletedIds)
      if (controller.signal.aborted) {
        return
      }
      if (await applyMessageEdits(result.messages, revision)) {
        reconciliationRequested = true
      }
      const current = state.value
      if (current.status === 'ready' && current.messages.some((message) => !checkedIds.has(message.id))) {
        reconciliationRequested = true
      }
    }
    return true
  } catch {
    if (!controller.signal.aborted) {
      reconciliationFailed.value = true
    }
  } finally {
    reconciliationTask = undefined
    isReconcilingHistory.value = false
  }
}

async function refreshHistory() {
  if (pendingAction.value === 'sending') {
    return
  }
  const attempt = unconfirmedSend
  const refreshed = await loadNewMessages()
  if (!refreshed || !(await (reconciliationTask ?? reconcileLoadedHistory()))) {
    return
  }
  const history = state.value
  if (!attempt || attempt !== unconfirmedSend || history.status !== 'ready') {
    return
  }
  const message = history.messages.find((message) => message.kind === 'sent' &&
    message.conversation_id === props.conversationId && message.sender_user_id === props.currentUserId &&
    message.client_message_id === attempt.clientMessageId)
  if (!message) {
    return
  }
  if (attempt.file !== null || message.file || message.edited_at) {
    // History metadata is insufficient to confirm the original file checksum.
    // Repeating the original attempt also verifies a caption edited since sending.
    await submitMessage(attempt, message.id)
  } else if (message.text === attempt.text) {
    confirmSendAttempt(attempt, true)
  }
}

function confirmSendAttempt(attempt: SendAttempt, recovered: boolean) {
  unconfirmedSend = null
  sendError.value = null
  sendRecovered.value = recovered
  if (draft.value === attempt.text && selectedFile.value === attempt.file) {
    draft.value = ''
    selectedFile.value = null
  }
}

function updatePageVisibility() {
  isPageVisible.value = document.visibilityState !== 'hidden'
}

function scheduleVisibleReadMarker() {
  if (readFrame !== undefined || searchOpen.value || !props.isVisible || !isPageVisible.value || controller.signal.aborted) {
    return
  }

  readFrame = window.requestAnimationFrame(() => {
    readFrame = undefined
    const history = historyBody.value
    if (!history || searchOpen.value || !props.isVisible || !isPageVisible.value || controller.signal.aborted) {
      return
    }

    const bounds = history.getBoundingClientRect()
    const top = Math.max(bounds.top + history.clientTop, 0)
    const bottom = Math.min(bounds.top + history.clientTop + history.clientHeight, window.innerHeight)
    if (bottom <= top) {
      return
    }

    let latestVisibleId = visibleReadId
    for (const message of history.querySelectorAll<HTMLElement>('[data-readable-message-id]')) {
      const id = Number(message.dataset.readableMessageId)
      if (id <= latestVisibleId) {
        continue
      }
      const rect = message.getBoundingClientRect()
      if (rect.top >= bottom) {
        break
      }
      if (rect.height > 0 && rect.bottom > top) {
        latestVisibleId = id
      }
    }
    if (latestVisibleId > visibleReadId) {
      visibleReadId = latestVisibleId
      void saveReadMarker()
    }
  })
}

async function saveReadMarker() {
  if (savingReadMarker || searchOpen.value || !props.isVisible || !isPageVisible.value || controller.signal.aborted) {
    return
  }

  savingReadMarker = true
  readMarkerFailed.value = false
  try {
    while (!searchOpen.value && props.isVisible && isPageVisible.value && visibleReadId > confirmedReadId) {
      const messageId = visibleReadId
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

watch([messagesForDisplay, () => props.isVisible, isPageVisible], scheduleVisibleReadMarker, { flush: 'post' })

async function loadOlder() {
  const history = state.value
  if (history.status !== 'ready' || history.nextCursor === null || pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'loading-older'
  olderLoadFailed.value = false
  try {
    const revision = reconciliationRevision
    const page = await requestPage({ before_id: history.nextCursor })
    const current = state.value
    if (page !== null && current.status === 'ready') {
      const scroller = historyBody.value
      // The author label can move to an older message when the two pages join.
      const firstMessage = scroller?.querySelector(`[data-message-id="${current.messages[0]?.id}"]`)
      const firstContent = firstMessage?.querySelector('.message-image, .message-text')
      const previousTop = props.isVisible && !searchOpen.value ? firstContent?.getBoundingClientRect().top : undefined
      const olderMessages = page.messages.filter((message) => !deletedMessageIds.has(message.id)).reverse()
      state.value = {
        status: 'ready',
        messages: [...olderMessages, ...current.messages],
        nextCursor: page.next_cursor,
      }
      if (scroller && firstContent && previousTop !== undefined) {
        await nextTick()
        if (props.isVisible && !searchOpen.value && !controller.signal.aborted) {
          scroller.scrollTop += firstContent.getBoundingClientRect().top - previousTop
        }
      }
      if (olderMessages.length > 0 && revision !== reconciliationRevision) {
        void reconcileLoadedHistory()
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

function handleEnter(event: KeyboardEvent) {
  if (event.isComposing || event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) {
    return
  }
  event.preventDefault()
  if (!event.repeat) {
    void send()
  }
}

async function send() {
  const history = state.value
  if (history.status !== 'ready' || !hasDraft.value || pendingAction.value !== null) {
    return
  }

  const attempt = unconfirmedSend?.text === draft.value && unconfirmedSend.file === selectedFile.value
    ? unconfirmedSend
    : { text: draft.value, file: selectedFile.value, clientMessageId: crypto.randomUUID() }
  await submitMessage(attempt)
}

async function submitMessage(attempt: SendAttempt, recoveredMessageId?: number) {
  if (pendingAction.value !== null) {
    return
  }
  pendingAction.value = 'sending'
  sendError.value = null
  sendRecovered.value = false
  unconfirmedSend = null
  try {
    const revision = reconciliationRevision
    const result = await sendConversationMessage(
      props.conversationId, attempt.text, attempt.clientMessageId, controller.signal, attempt.file ?? undefined,
    )
    if (controller.signal.aborted) {
      return
    }
    if (result.status === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result.status === 'sent') {
      if (result.message.sender_user_id !== props.currentUserId ||
        (recoveredMessageId !== undefined && result.message.id !== recoveredMessageId)) {
        throw new Error('Unexpected message sender or ID')
      }
      let needsReconciliation = revision !== reconciliationRevision
      if (recoveredMessageId === undefined) {
        followLatest.value = true
        mergeMessages([result.message], revision)
      } else {
        const stale = await applyMessageEdits([result.message], revision)
        needsReconciliation = needsReconciliation || stale
        if (controller.signal.aborted) {
          return
        }
      }
      confirmSendAttempt(attempt, recoveredMessageId !== undefined)
      if (needsReconciliation) {
        void reconcileLoadedHistory()
      }
    } else {
      sendError.value = result.status
      if (result.status === 'deleted' && recoveredMessageId !== undefined) {
        await removeDeletedMessages([recoveredMessageId])
        deletionRevision.value++
      }
    }
  } catch {
    if (!controller.signal.aborted) {
      unconfirmedSend = attempt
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

function handleStreamOpen() {
  streamStopped.value = false
  // The stream does not replay changes from before it opened.
  deletionRevision.value++
  editingRevision.value++
  reconcileAfterOpen = true
  void loadNewMessages()
}

function handleMessagesDeleted() {
  deletionRevision.value++
  void reconcileLoadedHistory()
}

function handleMessagesEdited() {
  editingRevision.value++
  void reconcileLoadedHistory()
}

function connectToEvents() {
  if (events && events.readyState !== EventSource.CLOSED) {
    return
  }

  streamStopped.value = false
  events = openConversationEvents(props.conversationId)
  events?.addEventListener('open', handleStreamOpen)
  events?.addEventListener('messages_changed', loadNewMessages)
  events?.addEventListener('messages_deleted', handleMessagesDeleted)
  events?.addEventListener('messages_edited', handleMessagesEdited)
  events?.addEventListener('error', handleStreamError)
}

onMounted(() => {
  document.addEventListener('visibilitychange', updatePageVisibility)
  window.addEventListener('scroll', scheduleVisibleReadMarker, { passive: true })
  window.addEventListener('resize', scheduleVisibleReadMarker)
  window.addEventListener('resize', resizeComposer)
  connectToEvents()
  void load()
})
onUnmounted(() => {
  document.removeEventListener('visibilitychange', updatePageVisibility)
  window.removeEventListener('scroll', scheduleVisibleReadMarker)
  window.removeEventListener('resize', scheduleVisibleReadMarker)
  window.removeEventListener('resize', resizeComposer)
  if (readFrame !== undefined) {
    window.cancelAnimationFrame(readFrame)
  }
  events?.close()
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
          :disabled="pendingAction !== null"
          @click="loadOlder"
        >
          {{ pendingAction === 'loading-older' ? 'Загружаем…' : 'Загрузить более ранние сообщения' }}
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
          :disabled="pendingAction === 'sending'"
        />
        <label class="field-label" for="message-draft">{{ selectedFile ? 'Подпись (необязательно)' : 'Сообщение' }}</label>
        <textarea
          id="message-draft"
          ref="composer"
          v-model="draft"
          class="field"
          :placeholder="selectedFile ? 'Добавить подпись…' : 'Написать сообщение…'"
          rows="1"
          :disabled="pendingAction === 'sending'"
          @keydown.enter="handleEnter"
          :required="selectedFile === null"
        ></textarea>
        <button class="button button--primary" type="submit" :disabled="pendingAction !== null || !hasDraft">
          {{ pendingAction === 'sending' ? 'Отправляем…' : 'Отправить' }}
        </button>
        <p v-if="sendError" role="alert">{{ sendErrors[sendError] }}</p>
        <button
          v-if="sendError === 'unconfirmed' || sendRecovered || newLoadFailed || reconciliationFailed"
          class="button refresh-history-button"
          type="button"
          :disabled="isLoadingNew || isReconcilingHistory || pendingAction === 'sending'"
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
