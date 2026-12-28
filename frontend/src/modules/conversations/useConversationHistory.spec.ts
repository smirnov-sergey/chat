import { flushPromises } from '@vue/test-utils'
import { effectScope, ref, type EffectScope } from 'vue'
import { afterEach, expect, test, vi } from 'vitest'
import type { getCurrentUser } from '../auth/api'
import { stubEventSource } from '../../test/stubEventSource'
import { openConversationEvents, type ConversationMessage, type ConversationMessagePage, type listConversationMessages, type reconcileConversationMessages } from './messagesApi'
import { useConversationHistory } from './useConversationHistory'

const scopes: EffectScope[] = []
afterEach(() => {
  scopes.splice(0).forEach((scope) => scope.stop())
  vi.unstubAllGlobals()
})

function message(id: number, overrides: Partial<ConversationMessage> = {}): ConversationMessage {
  return {
    id, conversation_id: 8, sender_user_id: 2, kind: 'sent', text: `Сообщение ${id}`,
    created_at: '2026-12-15T10:00:00Z', ...overrides,
  }
}

function page(messages: ConversationMessage[], nextCursor: number | null = null): ConversationMessagePage {
  return { messages, next_cursor: nextCursor }
}

function createHistory(firstUnreadId?: number) {
  const scope = effectScope()
  scopes.push(scope)
  const followLatest = ref(true)
  const onSessionExpired = vi.fn()
  const api = {
    listConversationMessages: vi.fn<typeof listConversationMessages>(),
    reconcileConversationMessages: vi.fn<typeof reconcileConversationMessages>(),
    openConversationEvents: vi.fn(openConversationEvents),
    getCurrentUser: vi.fn<typeof getCurrentUser>(),
  }
  const history = scope.run(() => useConversationHistory({
    conversationId: 8, currentUserId: 1, firstUnreadId: () => firstUnreadId, followLatest, onSessionExpired,
  }, api))!
  return { scope, history, api, followLatest, onSessionExpired }
}

test('loads the unread boundary outside the newest page and catches up in order', async () => {
  const { history, api } = createHistory(10)
  api.listConversationMessages
    .mockResolvedValueOnce(page([message(20), message(19)], 19))
    .mockResolvedValueOnce(page([message(10), message(11)], 11))
    .mockResolvedValueOnce(page([message(12), message(19), message(20)]))
  await history.load()

  expect(api.listConversationMessages.mock.calls.map((call) => call[2])).toEqual([undefined, { after_id: 9 }, { after_id: 11 }])
  expect(history.state.value).toEqual({ status: 'ready', messages: [10, 11, 12, 19, 20].map((id) => message(id)), nextCursor: 10 })
  expect(history.openedUnreadMessageId.value).toBe(10)
  expect(history.initialScrollMessageId.value).toBe(10)
  expect(history.newMessages.value).toBeNull()
})

test('keeps the older cursor on failure and prepends the same page on retry', async () => {
  const { history, api } = createHistory()
  api.listConversationMessages
    .mockResolvedValueOnce(page([message(12)], 12))
    .mockRejectedValueOnce(new Error('Network failed'))
    .mockResolvedValueOnce(page([message(11), message(10)]))
  await history.load()
  await history.loadOlder()
  expect(history.olderLoadFailed.value).toBe(true)
  expect(history.state.value).toEqual({ status: 'ready', messages: [message(12)], nextCursor: 12 })

  await history.loadOlder()
  expect(api.listConversationMessages.mock.calls.map((call) => call[2])).toEqual([undefined, { before_id: 12 }, { before_id: 12 }])
  expect(history.state.value).toEqual({ status: 'ready', messages: [10, 11, 12].map((id) => message(id)), nextCursor: null })
  expect(history.olderLoadFailed.value).toBe(false)
})

test('catches up from the history cursor even after a send returns a higher ID', async () => {
  const streams = stubEventSource()
  const { history, api, followLatest } = createHistory()
  const sent = message(15, { sender_user_id: 1 })
  api.listConversationMessages
    .mockResolvedValueOnce(page([message(12)]))
    .mockResolvedValueOnce(page([message(13), sent]))
  history.connectToEvents()
  await history.load()
  history.mergeMessages([sent], history.getRevision())
  followLatest.value = false
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()

  expect(api.listConversationMessages.mock.calls[1][2]).toEqual({ after_id: 12 })
  expect(history.state.value).toEqual({ status: 'ready', messages: [message(12), message(13), sent], nextCursor: null })
  expect(history.newMessages.value).toEqual({ firstId: 13, count: 1 })
  followLatest.value = true
  expect(history.newMessages.value).toBeNull()
})

test('preserves local editing and deletion against stale history responses', async () => {
  const { history, api } = createHistory(11)
  api.listConversationMessages.mockResolvedValueOnce(page([message(12), message(11)]))
  await history.load()
  const revision = history.getRevision()
  const edited = message(12, { text: 'Изменено', edited_at: '2026-12-15T10:05:00Z' })
  await history.applyLocalEdit(edited, revision)
  await history.applyLocalDeletion(11)
  history.mergeMessages([message(11), message(12)], revision)

  expect(history.state.value).toEqual({ status: 'ready', messages: [edited], nextCursor: null })
  expect(history.openedUnreadMessageId.value).toBe(12)
  expect(history.initialScrollMessageId.value).toBe(12)
  expect(history.editingRevision.value).toBe(1)
  expect(history.deletionRevision.value).toBe(1)
})

test('retries reconciliation when an older response arrives after a local edit', async () => {
  const { history, api } = createHistory()
  const original = message(12)
  const edited = message(12, { text: 'Изменено', edited_at: '2026-12-15T10:05:00Z' })
  api.listConversationMessages.mockResolvedValueOnce(page([original]))
  await history.load()
  let resolve!: (value: { messages: ConversationMessage[]; deletedIds: number[] }) => void
  api.reconcileConversationMessages
    .mockReturnValueOnce(new Promise((complete) => { resolve = complete }))
    .mockResolvedValueOnce({ messages: [edited], deletedIds: [] })

  const revision = history.getRevision()
  const reconciliation = history.reconcileLoadedHistory()
  await history.applyLocalEdit(edited, revision)
  resolve({ messages: [original], deletedIds: [] })
  await reconciliation

  expect(api.reconcileConversationMessages).toHaveBeenCalledTimes(2)
  expect(history.state.value).toEqual({ status: 'ready', messages: [edited], nextCursor: null })
  expect(history.isReconcilingHistory.value).toBe(false)
})

test('catches up and reconciles missed changes on stream reconnect', async () => {
  const streams = stubEventSource()
  const { history, api } = createHistory()
  const edited = message(12, { text: 'Изменено', edited_at: '2026-12-15T10:05:00Z' })
  api.listConversationMessages
    .mockResolvedValueOnce(page([message(12), message(11)]))
    .mockResolvedValueOnce(page([message(13)]))
  api.reconcileConversationMessages.mockResolvedValueOnce({ messages: [edited, message(13)], deletedIds: [11] })
  history.connectToEvents()
  await history.load()
  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()

  expect(api.listConversationMessages.mock.calls[1][2]).toEqual({ after_id: 12 })
  expect(api.reconcileConversationMessages).toHaveBeenCalledExactlyOnceWith(8, [11, 12, 13], expect.any(AbortSignal))
  expect(history.state.value).toEqual({ status: 'ready', messages: [edited, message(13)], nextCursor: null })
  expect(history.deletionRevision.value).toBe(1)
  expect(history.editingRevision.value).toBe(1)
})

test('closes the stream and ignores a pending history response after disposal', async () => {
  const streams = stubEventSource()
  const { scope, history, api, onSessionExpired } = createHistory()
  let resolve!: (value: ConversationMessagePage | null) => void
  api.listConversationMessages.mockReturnValueOnce(new Promise((complete) => { resolve = complete }))
  history.connectToEvents()
  const loading = history.load()
  const signal = api.listConversationMessages.mock.calls[0][1]
  scope.stop()
  expect(streams[0].close).toHaveBeenCalledOnce()
  expect(signal.aborted).toBe(true)
  resolve(page([message(12)]))
  await loading

  expect(history.state.value.status).toBe('loading')
  expect(onSessionExpired).not.toHaveBeenCalled()
})
