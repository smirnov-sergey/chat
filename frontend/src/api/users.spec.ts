import { afterEach, expect, test, vi } from 'vitest'
import { searchUsers, type UserSearchResult } from './users'

afterEach(() => vi.unstubAllGlobals())

test.each<{ name: string; users: UserSearchResult[] }>([
  { name: 'matches', users: [{ id: 8, username: 'alex', name: 'Алексей' }, { id: 9, username: 'alex_1', name: 'Александр' }] },
  { name: 'empty results', users: [] },
])('loads $name from the user search endpoint', async ({ users }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(users))
  vi.stubGlobal('fetch', fetchMock)
  const query = ' AlEx_ + %& '

  await expect(searchUsers(query, new AbortController().signal)).resolves.toEqual(users)
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  const url = new URL(request.url)
  expect(request.method).toBe('GET')
  expect(url.pathname).toBe('/api/users/search')
  expect(url.searchParams.get('q')).toBe(query)
  expect(request.body).toBeNull()
})

test.each([
  { status: 400, result: 'invalid-query' },
  { status: 401, result: 'session-expired' },
])('returns $result for HTTP $status', async ({ status, result }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(searchUsers('alex', new AbortController().signal)).resolves.toBe(result)
})

test.each([404, 500])('rejects user search HTTP %i', async (status) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status })))
  await expect(searchUsers('alex', new AbortController().signal))
    .rejects.toThrow(`User search request failed with HTTP ${status}`)
})

test.each([
  { name: 'null response', body: null },
  { name: 'unexpected object', body: { users: [] } },
  { name: 'null element', body: [null] },
  { name: 'invalid ID', body: [{ id: 0, username: 'alex', name: 'Алексей' }] },
  { name: 'missing username', body: [{ id: 8, name: 'Алексей' }] },
  { name: 'invalid name', body: [{ id: 8, username: 'alex', name: 123 }] },
  { name: 'more than ten results', body: Array.from({ length: 11 }, (_, i) => ({ id: i + 1, username: `alex_${i}`, name: 'Алексей' })) },
])('rejects $name', async ({ body }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(body)))
  await expect(searchUsers('alex', new AbortController().signal))
    .rejects.toThrow('Unexpected user search response')
})

test('forwards cancellation to the user search request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = searchUsers('alex', controller.signal)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})
