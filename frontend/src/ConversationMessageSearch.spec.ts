import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationMessageSearch from './ConversationMessageSearch.vue'
import type { ConversationMessage } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const message = {
  id: 12, conversation_id: 8, sender_user_id: 2, kind: 'sent',
  text: 'Привет, мир!', created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage

function openSearch() {
  return mount(ConversationMessageSearch, { props: { conversationId: 8 } })
}

test('searches only after submitting the trimmed query and displays the result', async () => {
  let finishRequest!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishRequest = resolve }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('  Привет  ')
  expect(fetchMock).not.toHaveBeenCalled()

  await wrapper.get('form').trigger('submit')
  expect(wrapper.get('[role="status"]').text()).toBe('Ищем сообщения…')
  const url = new URL(fetchMock.mock.calls[0][0].url)
  expect(url.pathname).toBe('/api/conversations/8/messages/search')
  expect(url.searchParams.get('q')).toBe('Привет')

  finishRequest(Response.json({ messages: [message], next_cursor: null }))
  await flushPromises()
  expect(wrapper.get('.message-search-results li').text()).toBe(message.text)
})

test.each(['', '  да  ', 'я'.repeat(101), 'abc\0'])('rejects invalid search input %s without a request', async (query) => {
  const fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue(query)
  await wrapper.get('form').trigger('submit')
  expect(wrapper.get('[role="alert"]').text()).toBe('Введите от 3 до 100 символов для поиска.')
  expect(fetchMock).not.toHaveBeenCalled()
})

test('counts Unicode code points and displays an empty search result', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  const query = '👋'.repeat(100)
  await wrapper.get('input').setValue(query)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[0][0].url).searchParams.get('q')).toBe(query)
  expect(wrapper.get('[role="status"]').text()).toBe('Сообщения не найдены.')
})

test.each([
  { status: 404, message: 'Переписка недоступна.' },
  { status: 500, message: 'Не удалось выполнить поиск.' },
])('allows retrying a failed search after HTTP $status', async ({ status, message }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe(message)

  await wrapper.get('input').setValue('Другой текст')
  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[1][0].url).searchParams.get('q')).toBe('Привет')
  expect(wrapper.get('[role="status"]').text()).toBe('Сообщения не найдены.')
})

test('discards a stale search response after submitting another query', async () => {
  let finishRequest!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishRequest = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await wrapper.get('input').setValue('Другой текст')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
  expect(wrapper.get('[role="status"]').text()).toBe('Сообщения не найдены.')
  finishRequest(Response.json({ messages: [message], next_cursor: null }))
  await flushPromises()
  expect(wrapper.find('.message-search-results').exists()).toBe(false)
})

test('aborts a pending search when the panel is unmounted', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>(() => {}))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  wrapper.unmount()
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test('emits session expiration on HTTP 401', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 })))
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})
