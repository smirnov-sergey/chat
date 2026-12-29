import { effectScope, type EffectScope } from 'vue'
import { afterEach, expect, test, vi } from 'vitest'
import type { ConversationListCursor, ConversationListPage, ConversationSummary, listConversationPage } from './api'
import { useConversationList } from './useConversationList'

const scopes: EffectScope[] = []
afterEach(() => scopes.splice(0).forEach((scope) => scope.stop()))

function conversation(id: number, overrides: Partial<ConversationSummary> = {}): ConversationSummary {
  return {
    id, type: 'direct', title: `Переписка ${id}`, created_at: '2026-12-21T12:00:00.123456Z',
    last_message: null, has_unread: false, ...overrides,
  }
}

function cursor(id: number): ConversationListCursor {
  return { id, activity_at: conversation(id).created_at }
}

function page(conversations: ConversationSummary[], nextCursor: ConversationListCursor | null = null): ConversationListPage {
  return { conversations, next_cursor: nextCursor }
}

function createList() {
  const scope = effectScope()
  scopes.push(scope)
  const listPage = vi.fn<typeof listConversationPage>()
  const onSessionExpired = vi.fn()
  const list = scope.run(() => useConversationList(onSessionExpired, listPage))!
  return { scope, list, listPage, onSessionExpired }
}

test('loads the first page and appends the next one only on request', async () => {
  const { list, listPage } = createList()
  const first = conversation(8)
  const second = conversation(7)
  listPage.mockResolvedValueOnce(page([first], cursor(8)))
    .mockResolvedValueOnce(page([first, second]))

  await list.load()
  expect(listPage).toHaveBeenCalledTimes(1)
  expect(list.state.value).toEqual({ status: 'ready', conversations: [first], nextCursor: cursor(8) })

  await list.loadMore()
  await list.loadMore()
  expect(listPage.mock.calls.map((call) => call[1])).toEqual([undefined, cursor(8)])
  expect(list.state.value).toEqual({ status: 'ready', conversations: [first, second], nextCursor: null })
})

test('retains the current page and cursor on failure and retries the same cursor', async () => {
  const { list, listPage } = createList()
  const first = conversation(8)
  listPage.mockResolvedValueOnce(page([first], cursor(8)))
    .mockRejectedValueOnce(new Error('Network failed'))
    .mockResolvedValueOnce(page([conversation(7)]))

  await list.load()
  await list.loadMore()
  expect(list.moreLoadFailed.value).toBe(true)
  expect(list.state.value).toEqual({ status: 'ready', conversations: [first], nextCursor: cursor(8) })

  await list.loadMore()
  expect(listPage.mock.calls.map((call) => call[1])).toEqual([undefined, cursor(8), cursor(8)])
  expect(list.moreLoadFailed.value).toBe(false)
  expect(list.state.value).toEqual({ status: 'ready', conversations: [first, conversation(7)], nextCursor: null })
})

test('refreshes the loaded pages from the start in server order', async () => {
  const { list, listPage } = createList()
  const updated = conversation(7, { has_unread: true })
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8)))
    .mockResolvedValueOnce(page([conversation(7)], cursor(7)))
    .mockResolvedValueOnce(page([updated], cursor(7)))
    .mockResolvedValueOnce(page([conversation(9)], cursor(9)))

  await list.load()
  await list.loadMore()
  await list.load()
  expect(listPage.mock.calls.map((call) => call[1])).toEqual([undefined, cursor(8), undefined, cursor(7)])
  expect(list.state.value).toEqual({ status: 'ready', conversations: [updated, conversation(9)], nextCursor: cursor(9) })
})

test('continues a refresh until the requested conversation is included', async () => {
  const { list, listPage } = createList()
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8)))
    .mockResolvedValueOnce(page([conversation(7)], cursor(7)))
    .mockResolvedValueOnce(page([conversation(6)], cursor(6)))

  await list.load(6)
  expect(listPage.mock.calls.map((call) => call[1])).toEqual([undefined, cursor(8), cursor(7)])
  expect(list.state.value).toEqual({ status: 'ready', conversations: [8, 7, 6].map((id) => conversation(id)), nextCursor: cursor(6) })
})

test('keeps the previous complete list if a refresh fails midway', async () => {
  const { list, listPage } = createList()
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8)))
    .mockResolvedValueOnce(page([conversation(7)]))
    .mockResolvedValueOnce(page([conversation(9)], cursor(9)))
    .mockRejectedValueOnce(new Error('Network failed'))

  await list.load()
  await list.loadMore()
  await list.load()
  expect(list.refreshFailed.value).toBe(true)
  expect(list.state.value).toEqual({ status: 'ready', conversations: [conversation(8), conversation(7)], nextCursor: null })
})

test('supports an initial loading error and an empty successful retry', async () => {
  const { list, listPage } = createList()
  listPage.mockRejectedValueOnce(new Error('Network failed')).mockResolvedValueOnce(page([]))
  await list.load()
  expect(list.state.value).toEqual({ status: 'error' })
  await list.load()
  expect(list.state.value).toEqual({ status: 'ready', conversations: [], nextCursor: null })
  expect(list.isLoading.value).toBe(false)
})

test('reports session expiration and does not publish an incomplete list', async () => {
  const { list, listPage, onSessionExpired } = createList()
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8))).mockResolvedValueOnce(null)
  await list.load()
  await list.loadMore()
  expect(onSessionExpired).toHaveBeenCalledOnce()
  expect(list.state.value).toEqual({ status: 'ready', conversations: [conversation(8)], nextCursor: cursor(8) })
  expect(list.moreLoadFailed.value).toBe(false)
})

test('rejects a cursor cycle across separate page requests', async () => {
  const { list, listPage } = createList()
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8)))
    .mockResolvedValueOnce(page([conversation(7)], cursor(7)))
    .mockResolvedValueOnce(page([conversation(6)], cursor(8)))
  await list.load()
  await list.loadMore()
  await list.loadMore()
  expect(list.moreLoadFailed.value).toBe(true)
  expect(list.state.value).toEqual({ status: 'ready', conversations: [conversation(8), conversation(7)], nextCursor: cursor(7) })
})

test('ignores a concurrent load more and cancels it when refreshing', async () => {
  const { list, listPage } = createList()
  let resolve!: (value: ConversationListPage) => void
  const pending = new Promise<ConversationListPage>((done) => { resolve = done })
  listPage.mockResolvedValueOnce(page([conversation(8)], cursor(8)))
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce(page([conversation(9)]))

  await list.load()
  const more = list.loadMore()
  expect(list.isLoading.value).toBe(true)
  await list.loadMore()
  expect(listPage).toHaveBeenCalledTimes(2)
  await list.load()
  expect(listPage.mock.calls[1][0].aborted).toBe(true)
  resolve(page([conversation(7)]))
  await more
  expect(list.state.value).toEqual({ status: 'ready', conversations: [conversation(9)], nextCursor: null })
  expect(list.isLoading.value).toBe(false)
})

test('aborts an active request when the scope is disposed', async () => {
  const { scope, list, listPage } = createList()
  let resolve!: (value: ConversationListPage) => void
  const pending = new Promise<ConversationListPage>((done) => { resolve = done })
  listPage.mockReturnValueOnce(pending)
  const loading = list.load()
  scope.stop()
  expect(listPage.mock.calls[0][0].aborted).toBe(true)
  resolve(page([conversation(8)]))
  await loading
  expect(list.state.value).toEqual({ status: 'loading' })
})
