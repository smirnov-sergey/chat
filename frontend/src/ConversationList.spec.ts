import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationList from './ConversationList.vue'
import type { ConversationSummary } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const aliceConversation = {
  id: 8,
  type: 'direct',
  title: 'Алиса',
  created_at: '2026-12-14T10:00:00Z',
  last_message: null,
  has_unread: false,
} satisfies ConversationSummary

test('shows conversation titles in the order received from the server', async () => {
  const conversations = [
    {
      id: 7,
      type: 'group',
      title: 'Команда',
      created_at: '2026-12-15T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
    aliceConversation,
    {
      id: 6,
      type: 'personal',
      title: 'Избранное',
      created_at: '2026-12-13T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
  ] satisfies ConversationSummary[]
  const fetchMock = vi.fn().mockResolvedValue(Response.json(conversations))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mount(ConversationList)
  expect(wrapper.get('[role="status"]').text()).toBe('Загружаем переписки…')
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/conversations` }),
  )
  await flushPromises()

  expect(wrapper.findAll('li').map((item) => item.text())).toEqual(['Команда', 'Алиса', 'Избранное'])
})

test('shows an empty state when the account has no conversations', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([])))
  const wrapper = mount(ConversationList)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})

test('allows retrying a failed request', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ConversationList)
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить переписки.')
  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})

async function submitDirectDialog() {
  const wrapper = mount(ConversationList)
  await flushPromises()
  await wrapper.get('input[name="recipient_username"]').setValue(' Alice ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  return wrapper
}

test('starts a direct dialogue by username and reloads the list', async () => {
  const { id, type, created_at } = aliceConversation
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(Response.json([aliceConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(fetchMock).toHaveBeenCalledTimes(3)
  const request = fetchMock.mock.calls[1][0]
  expect(request.url).toBe(`${window.location.origin}/api/conversations/direct`)
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ recipient_username: ' Alice ' })
  expect(fetchMock).toHaveBeenNthCalledWith(
    3,
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/conversations` }),
  )
  expect(wrapper.get('li').text()).toBe('Алиса')
})

test.each([
  { status: 400, message: 'Проверьте имя пользователя. Диалог с собой недоступен.' },
  { status: 404, message: 'Диалог недоступен. Проверьте имя пользователя собеседника.' },
])('keeps the form open after HTTP $status', async ({ status, message }) => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(wrapper.get('form [role="alert"]').text()).toBe(message)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test('reports an expired session when starting a direct dialogue returns HTTP 401', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
})
