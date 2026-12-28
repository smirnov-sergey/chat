import { nextTick, onScopeDispose, readonly, ref, watch, type Ref } from 'vue'
import { getCurrentUser } from '../auth/api'
import {
  listConversationMessages,
  reconcileConversationMessages,
  openConversationEvents,
  type ConversationMessage,
  type MessageHistoryCursor,
} from './messagesApi'

type HistoryState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; messages: ConversationMessage[]; nextCursor: number | null }

type HistoryOptions = {
  conversationId: number
  currentUserId: number
  firstUnreadId: () => number | undefined
  followLatest: Readonly<Ref<boolean>>
  onSessionExpired: () => void
  captureMessageAnchor?: (removedIds?: ReadonlySet<number>) => (() => void) | undefined
  captureOlderAnchor?: (firstMessageId: number | undefined) => (() => void) | undefined
  onMessagesRemoved?: (removedIds: ReadonlySet<number>, remaining: readonly ConversationMessage[]) => Promise<void>
}

const historyApi = { listConversationMessages, reconcileConversationMessages, openConversationEvents, getCurrentUser }

export function useConversationHistory(options: HistoryOptions, api = historyApi) {
  const controller = new AbortController()
  const state = ref<HistoryState>({ status: 'loading' })
  const openedUnreadMessageId = ref<number>()
  const initialScrollMessageId = ref<number>()
  const newMessages = ref<{ firstId: number; count: number } | null>(null)
  const deletionRevision = ref(0)
  const editingRevision = ref(0)
  const editedMessageRevisions = new Map<number, number>()
  const deletedMessageIds = new Set<number>()
  const isLoadingOlder = ref(false)
  const olderLoadFailed = ref(false)
  const newLoadFailed = ref(false)
  const isLoadingNew = ref(false)
  const isReconcilingHistory = ref(false)
  const reconciliationFailed = ref(false)
  const streamStopped = ref(false)
  let events: EventSource | null = null
  // Only history reads advance this cursor. A send can return a higher ID before earlier messages arrive.
  const lastHistoryId = ref(0)
  let latestIdAtOpen = 0
  let newMessagesRequested = false
  let reconciliationRequested = false
  let reconcileAfterOpen = false
  let reconciliationTask: Promise<boolean | undefined> | undefined
  let reconciliationRevision = 0
  let checkingSession = false

  watch(options.followLatest, (followsLatest) => {
    if (followsLatest) {
      newMessages.value = null
    }
  }, { flush: 'sync' })

  function resetUnreadBoundary() {
    initialScrollMessageId.value = options.firstUnreadId()
    openedUnreadMessageId.value = initialScrollMessageId.value
  }

  function clearInitialScrollMessage() {
    initialScrollMessageId.value = undefined
  }

  async function applyLocalDeletion(messageId: number) {
    await removeDeletedMessages([messageId])
    deletionRevision.value++
  }

  function applyLocalEdit(message: ConversationMessage, revision: number) {
    editingRevision.value++
    return applyMessageEdits([message], revision)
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

    const restorePosition = options.captureMessageAnchor?.()
    state.value = { ...history, messages: updatedMessages }
    await nextTick()
    restorePosition?.()
    return stale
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

    const restorePosition = options.captureMessageAnchor?.(removedIds)

    const firstUnreadId = openedUnreadMessageId.value
    if (firstUnreadId !== undefined && removedIds.has(firstUnreadId)) {
      const nextUnreadId = remaining.find((message) => message.id > firstUnreadId &&
        message.kind === 'sent' && message.sender_user_id !== options.currentUserId)?.id
      openedUnreadMessageId.value = nextUnreadId
      if (initialScrollMessageId.value === firstUnreadId) {
        initialScrollMessageId.value = nextUnreadId
      }
    }
    const firstNewId = newMessages.value?.firstId
    if (firstNewId !== undefined) {
      const remainingNew = remaining.filter((message) => message.id >= firstNewId &&
        message.kind === 'sent' && message.sender_user_id !== options.currentUserId)
      newMessages.value = remainingNew.length > 0
        ? { firstId: remainingNew[0].id, count: remainingNew.length }
        : null
    }
    state.value = { ...history, messages: remaining }
    if (options.onMessagesRemoved) {
      await options.onMessagesRemoved(removedIds, remaining)
    } else {
      await nextTick()
    }
    restorePosition?.()
  }

  async function requestPage(cursor?: MessageHistoryCursor) {
    const page = await api.listConversationMessages(options.conversationId, controller.signal, cursor)
    if (controller.signal.aborted) {
      return null
    }
    if (page === null) {
      options.onSessionExpired()
    }

    return page
  }

  async function load() {
    if (controller.signal.aborted || isLoadingOlder.value) {
      return
    }

    state.value = { status: 'loading' }
    olderLoadFailed.value = false
    const firstUnreadId = options.firstUnreadId()
    initialScrollMessageId.value = undefined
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
          initialScrollMessageId.value = firstUnreadId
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
      if (!options.followLatest.value && message.id > latestIdAtOpen && message.kind === 'sent' &&
        message.sender_user_id !== options.currentUserId && !byId.has(message.id)) {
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
        const result = await api.reconcileConversationMessages(options.conversationId, [...checkedIds], controller.signal)
        if (controller.signal.aborted) {
          return
        }
        if (result === null) {
          options.onSessionExpired()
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

  async function refreshMessages() {
    const refreshed = await loadNewMessages()
    if (!refreshed || !(await (reconciliationTask ?? reconcileLoadedHistory()))) {
      return
    }
    const history = state.value
    return history.status === 'ready' ? history.messages : undefined
  }

  async function loadOlder() {
    const history = state.value
    if (controller.signal.aborted || history.status !== 'ready' || history.nextCursor === null || isLoadingOlder.value) {
      return
    }

    isLoadingOlder.value = true
    olderLoadFailed.value = false
    try {
      const revision = reconciliationRevision
      const page = await requestPage({ before_id: history.nextCursor })
      const current = state.value
      if (page !== null && current.status === 'ready') {
        const restorePosition = options.captureOlderAnchor?.(current.messages[0]?.id)
        const olderMessages = page.messages.filter((message) => !deletedMessageIds.has(message.id)).reverse()
        state.value = {
          status: 'ready',
          messages: [...olderMessages, ...current.messages],
          nextCursor: page.next_cursor,
        }
        if (restorePosition) {
          await nextTick()
          restorePosition()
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
      isLoadingOlder.value = false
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
      const user = await api.getCurrentUser(controller.signal)
      if (user === null && !controller.signal.aborted) {
        events?.close()
        options.onSessionExpired()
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
    if (controller.signal.aborted || (events && events.readyState !== EventSource.CLOSED)) {
      return
    }

    streamStopped.value = false
    events = api.openConversationEvents(options.conversationId)
    events?.addEventListener('open', handleStreamOpen)
    events?.addEventListener('messages_changed', loadNewMessages)
    events?.addEventListener('messages_deleted', handleMessagesDeleted)
    events?.addEventListener('messages_edited', handleMessagesEdited)
    events?.addEventListener('error', handleStreamError)
  }

  onScopeDispose(() => {
    events?.close()
    controller.abort()
  })

  return {
    state: readonly(state),
    openedUnreadMessageId: readonly(openedUnreadMessageId),
    initialScrollMessageId: readonly(initialScrollMessageId),
    newMessages: readonly(newMessages),
    deletionRevision: readonly(deletionRevision),
    editingRevision: readonly(editingRevision),
    isLoadingOlder: readonly(isLoadingOlder),
    olderLoadFailed: readonly(olderLoadFailed),
    newLoadFailed: readonly(newLoadFailed),
    isLoadingNew: readonly(isLoadingNew),
    isReconcilingHistory: readonly(isReconcilingHistory),
    reconciliationFailed: readonly(reconciliationFailed),
    streamStopped: readonly(streamStopped),
    getRevision: () => reconciliationRevision,
    resetUnreadBoundary,
    clearInitialScrollMessage,
    applyLocalDeletion,
    applyLocalEdit,
    applyMessageEdits,
    mergeMessages,
    refreshMessages,
    reconcileLoadedHistory,
    load,
    loadOlder,
    connectToEvents,
  }
}

function messageContentChanged(current: ConversationMessage, updated: ConversationMessage) {
  return current.text !== updated.text || current.edited_at !== updated.edited_at || current.file?.id !== updated.file?.id
}
