import { afterEach, expect, test, vi } from 'vitest'
import { listGroupMessageReaders, type GroupMember } from './conversations'

afterEach(() => vi.unstubAllGlobals())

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
