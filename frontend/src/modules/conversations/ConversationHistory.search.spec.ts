import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, savedMessage, editedMessage, savedReadMarker, incomingForReading, stubVisibleMessages, stubFetch, historyProps, openHistory } from './historyTestSupport'

setupHistoryTests()

test.each(['direct', 'group', 'personal'] as const)('opens and closes message search in %s history', async (type) => {
  const fetchMock = stubFetch([savedMessage])
  // jsdom invalidates computed styles only for elements attached to the document.
  const wrapper = mount(ConversationHistory, {
    attachTo: document.body,
    props: { ...historyProps, conversationType: type, isVisible: true },
  })
  await flushPromises()
  await wrapper.get('textarea').setValue('Черновик')
  const toggle = wrapper.get('.conversation-search-toggle')

  expect(toggle.attributes('aria-expanded')).toBe('false')
  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('true')
  expect(wrapper.get('.message-search').isVisible()).toBe(true)
  expect(wrapper.get('.history-body').isVisible()).toBe(false)
  expect(wrapper.get('textarea').isVisible()).toBe(false)
  expect(fetchMock).toHaveBeenCalledTimes(1)

  await wrapper.get('.message-search').trigger('keydown', { key: 'Escape' })
  await flushPromises()
  expect(toggle.attributes('aria-expanded')).toBe('false')
  expect(wrapper.find('.message-search').exists()).toBe(false)
  expect(wrapper.get('.history-body').isVisible()).toBe(true)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test('preserves the older view and draft while SSE updates history behind search without marking search results as read', async () => {
  stubVisibleMessages()
  const streams = stubEventSource()
  const found = { ...incomingForReading, id: 8, text: 'Найденное сообщение' }
  const earlier = { ...found, id: 7, text: 'Предыдущее' }
  const incoming = { ...incomingForReading, id: 13, text: 'Новое входящее' }
  const markRead = vi.fn<(request: Request) => Promise<Response>>(savedReadMarker)
  const fetchMock = stubFetch([savedMessage], null, markRead)
    .mockResolvedValueOnce(Response.json({ messages: [found], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [earlier], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [found], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [incoming], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  Object.defineProperty(history.element, 'scrollHeight', { value: 800 })
  history.element.scrollTop = 100
  await history.trigger('scroll')
  await wrapper.get('textarea').setValue('Черновик')

  const toggle = wrapper.get('.conversation-search-toggle')
  await toggle.trigger('click')
  await wrapper.get('.message-search input').setValue('Найденное')
  await wrapper.get('.message-search-form').trigger('submit')
  await flushPromises()
  await wrapper.get('[data-search-result-id="8"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('.context-message-selected').attributes('data-context-message-id')).toBe('8')

  // The hidden scroll container can lose its position; its scroll events must not change followLatest.
  history.element.scrollTop = 0
  await history.trigger('scroll')
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[4][0].url).search).toBe('?after_id=12')
  expect(history.findAll('.message-text').map((item) => item.text())).toEqual([savedMessage.text.trim(), incoming.text])
  expect(markRead).not.toHaveBeenCalled()

  await toggle.trigger('click')
  await flushPromises()
  expect(history.element.scrollTop).toBe(100)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
  expect(wrapper.get('.new-message-count').text()).toBe('1')
  expect(wrapper.find('.message-context').exists()).toBe(false)
  expect(markRead).toHaveBeenCalledTimes(1)
  expect(await markRead.mock.calls[0][0].json()).toEqual({ message_id: 13 })
  expect(streams).toHaveLength(1)
})

test('returns to the latest history when it was being followed before search', async () => {
  const streams = stubEventSource()
  stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [{ ...incomingForReading, id: 13 }], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  let height = 800
  Object.defineProperties(history.element, {
    scrollHeight: { get: () => height }, clientHeight: { value: 200 },
  })
  history.element.scrollTop = 600
  await history.trigger('scroll')
  const toggle = wrapper.get('.conversation-search-toggle')
  await toggle.trigger('click')
  history.element.scrollTop = 0
  height = 900
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()

  await toggle.trigger('click')
  await flushPromises()
  expect(history.element.scrollTop).toBe(900)
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
})

test('updates search results on a deletion signal even outside the loaded main history', async () => {
  const streams = stubEventSource()
  const found = { ...savedMessage, id: 8, text: 'Найденное сообщение' }
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [found], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue('Черновик')
  await wrapper.get('.conversation-search-toggle').trigger('click')
  await wrapper.get('.message-search input').setValue('Найденное')
  await wrapper.get('.message-search-form').trigger('submit')
  await flushPromises()
  streams[0].dispatchEvent(new Event('messages_deleted'))
  await flushPromises()
  expect(fetchMock.mock.calls.slice(2).map(([request]) => new URL(request.url).search).sort()).toEqual([
    '?after_id=11', '?after_id=7',
  ])
  expect(wrapper.find('[data-search-result-id="8"]').exists()).toBe(false)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test.each(['messages_edited', 'open'])('refreshes an open context outside the main history on %s', async (event) => {
  const streams = stubEventSource()
  const found = { ...savedMessage, id: 8, text: 'Найденное сообщение' }
  const earlier = { ...found, id: 7, text: 'Предыдущее' }
  const edited = { ...found, text: 'Изменённое сообщение', edited_at: editedMessage.edited_at }
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [found], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [earlier], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [found], next_cursor: null }))
    .mockImplementation(async (request) => {
      const url = new URL(request.url)
      if (url.pathname.endsWith('/messages/search')) {
        return Response.json({ messages: [], next_cursor: null })
      }
      switch (url.search) {
        case '?after_id=6':
          return Response.json({ messages: [earlier, edited], next_cursor: null })
        case '?after_id=7':
          return Response.json({ messages: [edited], next_cursor: null })
        case '?after_id=11':
          return Response.json({ messages: [savedMessage], next_cursor: null })
        case '?after_id=12':
          return Response.json({ messages: [], next_cursor: null })
        default:
          throw new Error(`Unexpected request: ${request.url}`)
      }
    })
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue('Черновик')
  await wrapper.get('.conversation-search-toggle').trigger('click')
  await wrapper.get('.message-search input').setValue('Найденное')
  await wrapper.get('.message-search-form').trigger('submit')
  await flushPromises()
  await wrapper.get('[data-search-result-id="8"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('.context-message-selected p').text()).toBe(found.text)
  streams[0].dispatchEvent(new Event(event))
  await flushPromises()
  const requests = fetchMock.mock.calls.slice(4).map(([request]) => new URL(request.url).search)
  expect(requests.filter((query) => query === '?after_id=6')).toHaveLength(1)
  expect(wrapper.get('.context-message-selected p').text()).toBe(edited.text)
  expect(wrapper.get('.context-message-selected .message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock.mock.calls.slice(4).filter(([request]) => new URL(request.url).pathname.endsWith('/messages/search'))).toHaveLength(1)
  await wrapper.get('.message-context-heading button').trigger('click')
  await flushPromises()
  expect(wrapper.find('[data-search-result-id="8"]').exists()).toBe(false)
})

test('restores the visible message position when older history finishes loading during search', async () => {
  let finishOlder!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage, { ...savedMessage, id: 11 }], 11)
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishOlder = resolve }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  Object.defineProperties(history.element, {
    scrollHeight: { value: 800 }, clientHeight: { value: 200 },
  })
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this === history.element) {
      return new DOMRect(0, 0, 100, 200)
    }
    const rowIndex = Array.from(history.element.querySelectorAll('[data-message-id]')).indexOf(this)
    return new DOMRect(0, rowIndex * 50 - history.element.scrollTop, 100, 50)
  })
  history.element.scrollTop = 30
  await history.trigger('scroll')
  await history.get('button[type="button"]').trigger('click')
  const toggle = wrapper.get('.conversation-search-toggle')
  await toggle.trigger('click')
  history.element.scrollTop = 0

  finishOlder(Response.json({ messages: [{ ...savedMessage, id: 10 }], next_cursor: null }))
  await flushPromises()
  await toggle.trigger('click')
  await flushPromises()

  expect(history.element.scrollTop).toBe(80)
  expect(history.findAll('[data-message-id]').map((item) => item.attributes('data-message-id'))).toEqual(['10', '11', '12'])
  expect(fetchMock).toHaveBeenCalledTimes(2)
})
