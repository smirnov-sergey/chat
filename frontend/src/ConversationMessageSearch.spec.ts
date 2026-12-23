import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationMessageSearch from './ConversationMessageSearch.vue'
import type { ConversationMessage } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const message = {
  id: 12, conversation_id: 8, sender_user_id: 2, kind: 'sent',
  sender_username: 'boris',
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
  expect(wrapper.get('.search-result-text').element.textContent).toBe(message.text)
  expect(wrapper.get('.search-result-author').text()).toBe('boris')
  expect(wrapper.get('.search-result-meta time').attributes('datetime')).toBe(message.created_at)
  expect(wrapper.get('.search-result-text mark').text()).toBe('Привет')
})

test('shows the edit indicator and original time for edited search results', async () => {
  const edited = { ...message, id: 13, text: 'Привет ещё раз!', edited_at: '2026-12-15T10:05:00Z' }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ messages: [edited, message], next_cursor: null })))
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  const result = wrapper.get('[data-search-result-id="13"]')
  expect(result.get('.message-timestamp .message-edited-indicator').text()).toBe('изменено')
  expect(result.get('time').attributes('datetime')).toBe(edited.created_at)
  expect(result.get('mark').text()).toBe('Привет')
  expect(wrapper.get('[data-search-result-id="12"]').find('.message-edited-indicator').exists()).toBe(false)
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

test('highlights every literal case-insensitive match without interpreting message text as HTML', async () => {
  const text = 'A+B и a+b <img src=x>'
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({
    messages: [{ ...message, text }], next_cursor: null,
  })))
  const wrapper = openSearch()
  await wrapper.get('input').setValue('a+b')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  const result = wrapper.get('.search-result-text')
  expect(result.element.textContent).toBe(text)
  expect(result.findAll('mark').map((part) => part.text())).toEqual(['A+B', 'a+b'])
  expect(result.find('img').exists()).toBe(false)
})

test('appends search pages in order using the submitted query until the cursor is absent', async () => {
  let finishPage!: (response: Response) => void
  const second = { ...message, id: 9, text: 'Привет ещё раз' }
  const third = { ...message, id: 6, text: 'Привет раньше' }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: message.id }))
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishPage = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [third], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('input').setValue('Ещё не отправлено')
  const more = wrapper.get('.message-search-more')

  await more.trigger('click')
  expect(more.attributes('disabled')).toBeDefined()
  expect(wrapper.findAll('.search-result-text')).toHaveLength(1)
  const secondURL = new URL(fetchMock.mock.calls[1][0].url)
  expect(secondURL.searchParams.get('q')).toBe('Привет')
  expect(secondURL.searchParams.get('before_id')).toBe('12')

  finishPage(Response.json({ messages: [second], next_cursor: second.id }))
  await flushPromises()
  expect(wrapper.findAll('.search-result-text').map((item) => item.element.textContent)).toEqual([message.text, second.text])
  await more.trigger('click')
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[2][0].url).searchParams.get('before_id')).toBe('9')
  expect(wrapper.findAll('.search-result-text').map((item) => item.element.textContent)).toEqual([message.text, second.text, third.text])
  expect(wrapper.find('.message-search-more').exists()).toBe(false)
  expect(wrapper.get('input').element.value).toBe('Ещё не отправлено')
})

test('retains existing results and retries the same cursor after loading another page fails', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: message.id }))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: message.id }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const more = wrapper.get('.message-search-more')

  await more.trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить следующие результаты.')
  expect(wrapper.get('.search-result-text').element.textContent).toBe(message.text)
  await more.trigger('click')
  await flushPromises()
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  await more.trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.slice(1).map(([request]) => new URL(request.url).searchParams.get('before_id'))).toEqual(['12', '12', '12'])
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.find('.message-search-more').exists()).toBe(false)
  expect(wrapper.get('.search-result-text').element.textContent).toBe(message.text)
})

test('discards an old pagination response when a new search is submitted', async () => {
  let finishPage!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: message.id }))
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishPage = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.message-search-more').trigger('click')
  await wrapper.get('input').setValue('Другой текст')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  finishPage(Response.json({ messages: [{ ...message, id: 9 }], next_cursor: null }))
  await flushPromises()
  expect(wrapper.get('[role="status"]').text()).toBe('Сообщения не найдены.')
  expect(wrapper.find('.message-search-results').exists()).toBe(false)
})

test('clears loaded search results if access is lost on the next page', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: message.id }))
    .mockResolvedValueOnce(new Response(null, { status: 404 })))
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.message-search-more').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Переписка недоступна.')
  expect(wrapper.find('.message-search-results').exists()).toBe(false)
})

test('opens the selected message context and returns to the same search results', async () => {
  const older = { ...message, id: 11, text: 'Предыдущее сообщение' }
  const newer = { ...message, id: 13, text: 'Следующее сообщение' }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: message.id }))
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  // jsdom invalidates computed styles only for elements attached to the document.
  const wrapper = mount(ConversationMessageSearch, {
    attachTo: document.body,
    props: { conversationId: 8 },
  })
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  wrapper.get('.message-search').element.scrollTop = 90

  await wrapper.get('[data-search-result-id="12"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('.search-results-view').isVisible()).toBe(false)
  expect(wrapper.get('.message-context').isVisible()).toBe(true)
  expect(wrapper.findAll('[data-context-message-id]').map((item) => item.attributes('data-context-message-id')))
    .toEqual(['11', '12', '13'])
  const selected = wrapper.get('.context-message-selected')
  expect(selected.attributes('data-context-message-id')).toBe('12')
  expect(selected.attributes('aria-current')).toBe('location')
  expect(new URL(fetchMock.mock.calls[1][0].url).search).toBe('?before_id=12')
  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=11')

  await wrapper.get('.message-context-heading button').trigger('click')
  await flushPromises()
  expect(wrapper.find('.message-context').exists()).toBe(false)
  expect(wrapper.get('.search-results-view').isVisible()).toBe(true)
  expect(wrapper.get('.message-search').element.scrollTop).toBe(90)
  expect(wrapper.get('input').element.value).toBe('Привет')
  expect(wrapper.find('.message-search-more').exists()).toBe(true)
  expect(fetchMock).toHaveBeenCalledTimes(3)
})

test('cancels the context requests when returning to the search results', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockReturnValueOnce(new Promise<Response>(() => {}))
    .mockReturnValueOnce(new Promise<Response>(() => {}))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('[data-search-result-id="12"]').trigger('click')
  expect(wrapper.get('.message-context [role="status"]').text()).toBe('Загружаем историю…')
  await wrapper.get('.message-context-heading button').trigger('click')

  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(fetchMock.mock.calls.slice(1).every(([request]) => request.signal.aborted)).toBe(true)
  expect(wrapper.find('.message-context').exists()).toBe(false)
  expect(wrapper.get('.search-results-view').isVisible()).toBe(true)
})

test('removes deleted search results and preserves the submitted query and pagination cursor', async () => {
  const older = { ...message, id: 9 }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [message, older], next_cursor: 9 }))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('input').setValue('Новый черновик запроса')
  await wrapper.setProps({ deletionRevision: 1 })
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[1][0].url).search).toBe('?after_id=8')
  expect(wrapper.find('[data-search-result-id="9"]').exists()).toBe(false)
  expect(wrapper.find('[data-search-result-id="12"]').exists()).toBe(true)
  expect(wrapper.get('input').element.value).toBe('Новый черновик запроса')
  await wrapper.get('.message-search-more').trigger('click')
  await flushPromises()
  const url = new URL(fetchMock.mock.calls[2][0].url)
  expect(url.searchParams.get('q')).toBe('Привет')
  expect(url.searchParams.get('before_id')).toBe('9')
})

test('checks a search response when deletion occurs while it is pending', async () => {
  let finishSearch!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishSearch = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await wrapper.setProps({ deletionRevision: 1 })
  expect(fetchMock).toHaveBeenCalledOnce()
  finishSearch(Response.json({ messages: [message], next_cursor: null }))
  await flushPromises()
  expect(wrapper.find('.message-search-results').exists()).toBe(false)
  expect(wrapper.get('[role="status"]').text()).toBe('Сообщения не найдены.')
})

test('removes a result when opening its context reveals the message is unavailable', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null })))
  const wrapper = openSearch()
  await wrapper.get('input').setValue('Привет')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('[data-search-result-id="12"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('.message-context [role="alert"]').text()).toBe('Сообщение недоступно.')
  await wrapper.get('.message-context-heading button').trigger('click')
  expect(wrapper.find('.message-search-results').exists()).toBe(false)
})
