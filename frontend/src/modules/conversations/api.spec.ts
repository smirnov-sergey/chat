import { afterEach, expect, test, vi } from 'vitest'
import { listConversationPage, listConversations, type ConversationSummary } from './api'

afterEach(() => vi.unstubAllGlobals())

const first: ConversationSummary = {
  id: 8, type: 'direct', title: 'Анна', created_at: '2026-12-21T12:00:00.123456Z', last_message: null, has_unread: false,
}
const second: ConversationSummary = { ...first, id: 7, title: 'Олег' }
const cursor = { id: first.id, activity_at: first.created_at }

test('loads only one conversation page and returns its continuation', async () => {
  const page = { conversations: [first], next_cursor: cursor }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(page))
  vi.stubGlobal('fetch', fetchMock)

  await expect(listConversationPage(new AbortController().signal)).resolves.toEqual(page)
  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(fetchMock.mock.calls[0][0].url).toBe(`${window.location.origin}/api/conversations`)
})

test('passes both cursor fields without losing timestamp precision', async () => {
  const page = { conversations: [second], next_cursor: null }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(page))
  vi.stubGlobal('fetch', fetchMock)

  await expect(listConversationPage(new AbortController().signal, cursor)).resolves.toEqual(page)
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const query = new URL(fetchMock.mock.calls[0][0].url).searchParams
  expect(query.get('before_id')).toBe(String(cursor.id))
  expect(query.get('before_activity_at')).toBe(cursor.activity_at)
})

test('accepts an empty final conversation page', async () => {
  const page = { conversations: [], next_cursor: null }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(page)))

  await expect(listConversationPage(new AbortController().signal, cursor)).resolves.toEqual(page)
})

test('returns null when the conversation page request has an expired session', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 })))

  await expect(listConversationPage(new AbortController().signal, cursor)).resolves.toBeNull()
})

test('reports an unsuccessful conversation page request', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 500 })))

  await expect(listConversationPage(new AbortController().signal)).rejects.toThrow('HTTP 500')
})

test.each([
  { conversations: [first] },
  { conversations: null, next_cursor: null },
  { conversations: [first], next_cursor: { ...cursor, id: 0 } },
  { conversations: [first], next_cursor: { ...cursor, activity_at: 'invalid' } },
])('rejects a malformed conversation page %#', async (page) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(page)))

  await expect(listConversationPage(new AbortController().signal)).rejects.toThrow('Unexpected conversation list response')
})

test('rejects an empty page that claims to have a continuation', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ conversations: [], next_cursor: cursor })))

  await expect(listConversationPage(new AbortController().signal)).rejects.toThrow('Conversation list cursor did not advance')
})

test('rejects a page that returns its request cursor', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ conversations: [second], next_cursor: cursor })))

  await expect(listConversationPage(new AbortController().signal, cursor)).rejects.toThrow('Conversation list cursor did not advance')
})

test('forwards cancellation to the conversation page request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = listConversationPage(controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test('loads every conversation page using the exact cursor timestamp', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ conversations: [first], next_cursor: cursor }))
    .mockResolvedValueOnce(Response.json({ conversations: [first, second], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(listConversations(new AbortController().signal)).resolves.toEqual([first, second])
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(new URL(fetchMock.mock.calls[0][0].url).search).toBe('')
  const query = new URL(fetchMock.mock.calls[1][0].url).searchParams
  expect(query.get('before_id')).toBe(String(cursor.id))
  expect(query.get('before_activity_at')).toBe(cursor.activity_at)
})

test('returns session expiration instead of a partial list', async () => {
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ conversations: [first], next_cursor: cursor }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)
  await expect(listConversations(new AbortController().signal)).resolves.toBeNull()
})

test('rejects a cycle of conversation list cursors', async () => {
  const secondCursor = { id: second.id, activity_at: second.created_at }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ conversations: [first], next_cursor: cursor }))
    .mockResolvedValueOnce(Response.json({ conversations: [second], next_cursor: secondCursor }))
    .mockResolvedValueOnce(Response.json({ conversations: [first], next_cursor: cursor }))
  vi.stubGlobal('fetch', fetchMock)
  await expect(listConversations(new AbortController().signal)).rejects.toThrow('Conversation list cursor did not advance')
  expect(fetchMock).toHaveBeenCalledTimes(3)
})
