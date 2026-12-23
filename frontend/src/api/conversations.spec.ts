import { afterEach, expect, test, vi } from 'vitest'
import {
  deleteConversationMessage,
  editConversationMessage,
  reconcileConversationMessages,
  listGroupMessageReaders,
  loadConversationMessageContext,
  searchConversationMessages,
  sendConversationMessage,
  type ConversationMessage,
  type ConversationMessagePage,
  type GroupMember,
} from './conversations'

afterEach(() => vi.unstubAllGlobals())

test('returns deleted when a message send is rejected with HTTP 410', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ error: 'message deleted' }, { status: 410 })))
  await expect(sendConversationMessage(7, 'Привет', '0c9346c6-bc87-4a2d-b813-22c4110d3a14', new AbortController().signal))
    .resolves.toEqual({ status: 'deleted' })
})

const uneditedMessage: ConversationMessage = {
  id: 50,
  conversation_id: 7,
  sender_user_id: 8,
  sender_username: 'anna',
  kind: 'sent',
  client_message_id: '0c9346c6-bc87-4a2d-b813-22c4110d3a14',
  text: '  Исправление 👋\n',
  created_at: '2026-12-23T12:00:00Z',
}
const editedMessage: ConversationMessage = {
  ...uneditedMessage,
  edited_at: '2026-12-23T12:05:00Z',
}

test('accepts the current edited message when repeating the original send', async () => {
  const originalText = 'Первоначальный текст'
  const clientMessageId = editedMessage.client_message_id!
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(editedMessage, { status: 201 }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(sendConversationMessage(7, originalText, clientMessageId, new AbortController().signal))
    .resolves.toEqual({ status: 'sent', message: editedMessage })
  expect(await fetchMock.mock.calls[0][0].json()).toEqual({ text: originalText, client_message_id: clientMessageId })
})

test.each([
  uneditedMessage,
  { ...editedMessage, edited_at: 'invalid' },
])('rejects a send response with a different text without a valid edit timestamp', async (message) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(message, { status: 201 })))
  await expect(sendConversationMessage(7, 'Первоначальный текст', editedMessage.client_message_id!, new AbortController().signal))
    .rejects.toThrow('Unexpected message response')
})

test.each([
  { name: 'edited message', message: editedMessage },
  { name: 'unchanged message', message: uneditedMessage },
])('returns the $name from the editing endpoint', async ({ message }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(message))
  vi.stubGlobal('fetch', fetchMock)

  await expect(editConversationMessage(7, 50, message.text, new AbortController().signal))
    .resolves.toEqual({ status: 'edited', message })
  expect(fetchMock).toHaveBeenCalledOnce()
  const request = fetchMock.mock.calls[0][0]
  const url = new URL(request.url)
  expect(request.method).toBe('PATCH')
  expect(url.pathname).toBe('/api/conversations/7/messages/50')
  expect(url.search).toBe('')
  expect(request.headers.get('Content-Type')).toContain('application/json')
  expect(await request.json()).toEqual({ text: message.text })
})

test.each([
  { status: 400, result: 'invalid-message' },
  { status: 413, result: 'invalid-message' },
  { status: 401, result: 'session-expired' },
  { status: 403, result: 'forbidden' },
  { status: 404, result: 'not-found' },
])('returns $result for message editing HTTP $status', async ({ status, result }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(editConversationMessage(7, 50, editedMessage.text, new AbortController().signal))
    .resolves.toEqual({ status: result })
})

test.each([201, 415, 500])('rejects unexpected message editing HTTP %i', async (status) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(editedMessage, { status })))
  await expect(editConversationMessage(7, 50, editedMessage.text, new AbortController().signal))
    .rejects.toThrow(`Unexpected message editing response (HTTP ${status})`)
})

test.each([
  { name: 'null response', body: null },
  { name: 'wrong message', body: { ...editedMessage, id: 51 } },
  { name: 'wrong conversation', body: { ...editedMessage, conversation_id: 9 } },
  { name: 'system message', body: { ...editedMessage, kind: 'joined_by_link' } },
  { name: 'different text', body: { ...editedMessage, text: 'Другой текст' } },
  { name: 'invalid sender', body: { ...editedMessage, sender_user_id: 0 } },
  { name: 'missing client message ID', body: { ...editedMessage, client_message_id: undefined } },
  { name: 'invalid creation date', body: { ...editedMessage, created_at: 'invalid' } },
  { name: 'invalid edit date', body: { ...editedMessage, edited_at: 'invalid' } },
  { name: 'null edit date', body: { ...editedMessage, edited_at: null } },
])('rejects message editing response with $name', async ({ body }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(body)))
  await expect(editConversationMessage(7, 50, editedMessage.text, new AbortController().signal))
    .rejects.toThrow('Unexpected message editing response (HTTP 200)')
})

test('forwards cancellation to the message editing request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = editConversationMessage(7, 50, editedMessage.text, controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test.each(['self', 'all'] as const)('deletes a message with scope %s', async (scope) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(deleteConversationMessage(7, 50, scope, new AbortController().signal)).resolves.toBe('deleted')
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  const url = new URL(request.url)
  expect(request.method).toBe('DELETE')
  expect(url.pathname).toBe('/api/conversations/7/messages/50')
  expect(url.search).toBe(`?scope=${scope}`)
  expect(request.body).toBeNull()
})

test.each([
  { status: 400, result: 'invalid' },
  { status: 401, result: 'session-expired' },
  { status: 403, result: 'forbidden' },
  { status: 404, result: 'not-found' },
])('returns $result for message deletion HTTP $status', async ({ status, result }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(deleteConversationMessage(7, 50, 'all', new AbortController().signal)).resolves.toBe(result)
})

test.each([200, 500])('rejects unexpected message deletion HTTP %i', async (status) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(deleteConversationMessage(7, 50, 'all', new AbortController().signal))
    .rejects.toThrow(`Message deletion request failed with HTTP ${status}`)
})

test('forwards cancellation to the message deletion request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = deleteConversationMessage(7, 50, 'self', controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test.each<{ name: string; readers: GroupMember[] }>([
  { name: 'readers', readers: [{ user_id: 8, username: 'anna' }, { user_id: 9, username: 'petr' }] },
  { name: 'empty list', readers: [] },
])('loads $name from the message endpoint', async ({ readers }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(readers))
  vi.stubGlobal('fetch', fetchMock)

  const controller = new AbortController()
  await expect(listGroupMessageReaders(7, 50, controller.signal)).resolves.toEqual(readers)
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  expect(request.method).toBe('GET')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/messages/50/readers')
  expect(request.body).toBeNull()
})

test.each([
  { status: 401, result: 'session-expired' },
  { status: 404, result: 'not-found' },
])('returns $result for HTTP $status', async ({ status, result }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(listGroupMessageReaders(7, 50, new AbortController().signal)).resolves.toBe(result)
})

test.each([
  { name: 'server error', status: 500, body: { error: 'internal server error' } },
  { name: 'unexpected response', status: 200, body: { readers: [] } },
  { name: 'null response', status: 200, body: null },
])('rejects a $name', async ({ status, body }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(body, { status })))
  await expect(listGroupMessageReaders(7, 50, new AbortController().signal))
    .rejects.toThrow(`Group message readers request failed with HTTP ${status}`)
})

test('forwards cancellation to the group message readers request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = listGroupMessageReaders(7, 50, controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test.each<{ name: string; beforeId?: number; page: ConversationMessagePage }>([
  {
    name: 'first search page',
    page: {
      messages: [{
        id: 50, conversation_id: 7, sender_user_id: 8, kind: 'sent',
        text: 'Привет + %_\\&', created_at: '2026-12-21T12:00:00Z',
      }],
      next_cursor: 50,
    },
  },
  { name: 'next search page', beforeId: 50, page: { messages: [], next_cursor: null } },
])('loads the $name with the search query and cursor', async ({ beforeId, page }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(page))
  vi.stubGlobal('fetch', fetchMock)
  const query = 'Привет + %_\\&'

  await expect(searchConversationMessages(7, query, new AbortController().signal, beforeId)).resolves.toEqual(page)
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  const url = new URL(request.url)
  expect(request.method).toBe('GET')
  expect(url.pathname).toBe('/api/conversations/7/messages/search')
  expect(url.searchParams.get('q')).toBe(query)
  expect(url.searchParams.get('before_id')).toBe(beforeId === undefined ? null : String(beforeId))
  expect(request.body).toBeNull()
})

test.each([
  { status: 400, result: 'invalid-query' },
  { status: 401, result: 'session-expired' },
  { status: 404, result: 'not-found' },
])('returns $result for message search HTTP $status', async ({ status, result }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(searchConversationMessages(7, 'привет', new AbortController().signal)).resolves.toBe(result)
})

test('rejects an unsuccessful message search request', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 500 })))
  await expect(searchConversationMessages(7, 'привет', new AbortController().signal))
    .rejects.toThrow('Message search request failed with HTTP 500')
})

test.each([
  { name: 'null response', body: null },
  { name: 'missing messages', body: { next_cursor: null } },
  { name: 'null messages', body: { messages: null, next_cursor: null } },
  { name: 'missing cursor', body: { messages: [] } },
  { name: 'zero cursor', body: { messages: [], next_cursor: 0 } },
  { name: 'negative cursor', body: { messages: [], next_cursor: -1 } },
  { name: 'non-integer cursor', body: { messages: [], next_cursor: 1.5 } },
])('rejects a search page with $name', async ({ body }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(body)))
  await expect(searchConversationMessages(7, 'привет', new AbortController().signal))
    .rejects.toThrow('Unexpected message search response')
})

test('forwards cancellation to the message search request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = searchConversationMessages(7, 'привет', controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

function contextMessage(id: number): ConversationMessage {
  return {
    id, conversation_id: 7, sender_user_id: 8, kind: 'sent',
    text: `Сообщение ${id}`, created_at: '2026-12-21T12:00:00Z',
  }
}

test('returns current cached messages and deleted IDs while skipping unloaded ID ranges', async () => {
  const edited = { ...contextMessage(10), text: 'Исправлено', edited_at: '2026-12-21T12:05:00Z' }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(4), contextMessage(8), edited, contextMessage(20)], next_cursor: 20 }))
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(5001)], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(reconcileConversationMessages(7, [5000, 10, 4, 9, 10], new AbortController().signal))
    .resolves.toEqual({ messages: [contextMessage(4), edited], deletedIds: [9, 5000] })
  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '?after_id=3', '?after_id=4999',
  ])
})

test('stops comparing history once the last cached message is covered', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [12, 14, 15, 16].map(contextMessage), next_cursor: 16 }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(reconcileConversationMessages(7, [12, 13, 14], new AbortController().signal))
    .resolves.toEqual({ messages: [contextMessage(12), contextMessage(14)], deletedIds: [13] })
  expect(fetchMock).toHaveBeenCalledOnce()
})

test('finds all missing cached IDs when the history ends', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(reconcileConversationMessages(7, [50, 51, 52], new AbortController().signal))
    .resolves.toEqual({ messages: [], deletedIds: [50, 51, 52] })
  await expect(reconcileConversationMessages(7, [], new AbortController().signal))
    .resolves.toEqual({ messages: [], deletedIds: [] })
  expect(fetchMock).toHaveBeenCalledOnce()
})

test('returns session expiration instead of a partial reconciliation result', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(51)], next_cursor: 51 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 })))
  await expect(reconcileConversationMessages(7, [50, 51, 60], new AbortController().signal)).resolves.toBeNull()
})

test.each([
  { messages: [contextMessage(51)], next_cursor: 49, error: 'Unexpected message history cursor' },
  { messages: [], next_cursor: 51, error: 'Unexpected message history cursor' },
  { messages: [contextMessage(52), contextMessage(51)], next_cursor: null, error: 'Unexpected message history order' },
])('rejects invalid pagination during reconciliation', async ({ messages, next_cursor, error }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ messages, next_cursor })))
  await expect(reconcileConversationMessages(7, [50, 60], new AbortController().signal)).rejects.toThrow(error)
})

test('collects current messages from multiple pages for one cached range', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(50), contextMessage(52)], next_cursor: 52 }))
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(53), contextMessage(54)], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(reconcileConversationMessages(7, [50, 51, 53], new AbortController().signal))
    .resolves.toEqual({ messages: [contextMessage(50), contextMessage(53)], deletedIds: [51] })
  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '?after_id=49', '?after_id=52',
  ])
})

test.each([
  { anchor: 50, older: [49, 45], newer: [50, 52], olderCursor: 45, newerCursor: 52 },
  { anchor: 1, older: [], newer: [1, 2], olderCursor: null, newerCursor: null },
  { anchor: 50, older: [49], newer: [50], olderCursor: null, newerCursor: null },
])('loads a chronological context around message $anchor using two pages', async ({ anchor, older, newer, olderCursor, newerCursor }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: older.map(contextMessage), next_cursor: olderCursor }))
    .mockResolvedValueOnce(Response.json({ messages: newer.map(contextMessage), next_cursor: newerCursor }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(loadConversationMessageContext(7, anchor, new AbortController().signal))
    .resolves.toEqual([...older].reverse().concat(newer).map(contextMessage))
  expect(fetchMock).toHaveBeenCalledTimes(2)
  const requests = fetchMock.mock.calls.map(([request]) => new URL(request.url))
  expect(requests.map((url) => url.pathname)).toEqual([
    '/api/conversations/7/messages', '/api/conversations/7/messages',
  ])
  expect(requests.map((url) => url.search)).toEqual([`?before_id=${anchor}`, `?after_id=${anchor - 1}`])
})

test.each([{ ids: [] }, { ids: [51, 52] }])('returns not-found if the selected message is missing from history', async ({ ids }) => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(45)], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: ids.map(contextMessage), next_cursor: null })))

  await expect(loadConversationMessageContext(7, 50, new AbortController().signal)).resolves.toBe('not-found')
})

test.each([0, 1])('returns session expiration when context request %i responds with HTTP 401', async (expiredIndex) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  for (let index = 0; index < 2; index++) {
    fetchMock.mockResolvedValueOnce(index === expiredIndex
      ? new Response(null, { status: 401 })
      : Response.json({ messages: [contextMessage(50)], next_cursor: null }))
  }
  vi.stubGlobal('fetch', fetchMock)

  await expect(loadConversationMessageContext(7, 50, new AbortController().signal)).resolves.toBe('session-expired')
})

test('rejects the message context if a history request fails', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [contextMessage(49)], next_cursor: null }))
    .mockResolvedValueOnce(new Response(null, { status: 503 })))

  await expect(loadConversationMessageContext(7, 50, new AbortController().signal))
    .rejects.toThrow('Conversation history request failed with HTTP 503')
})

test('forwards cancellation to both context requests', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = loadConversationMessageContext(7, 50, controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls).toHaveLength(2)
  expect(fetchMock.mock.calls.every(([request]) => request.signal.aborted)).toBe(true)
})
