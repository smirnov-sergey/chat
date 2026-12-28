import { afterEach, expect, test, vi } from 'vitest'
import { listConversations, type ConversationSummary } from './api'

afterEach(() => vi.unstubAllGlobals())

const first: ConversationSummary = {
  id: 8, type: 'direct', title: 'Анна', created_at: '2026-12-21T12:00:00.123456Z', last_message: null, has_unread: false,
}
const second: ConversationSummary = { ...first, id: 7, title: 'Олег' }
const cursor = { id: first.id, activity_at: first.created_at }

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

test('rejects a repeated cursor', async () => {
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ conversations: [first], next_cursor: cursor }))
    .mockResolvedValueOnce(Response.json({ conversations: [second], next_cursor: cursor }))
  vi.stubGlobal('fetch', fetchMock)
  await expect(listConversations(new AbortController().signal)).rejects.toThrow('Conversation list cursor did not advance')
  expect(fetchMock).toHaveBeenCalledTimes(2)
})
