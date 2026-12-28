import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import type { ConversationMessage } from './messagesApi'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, savedMessage, savedReadMarker, incomingForReading, stubVisibleMessages, stubFetch, openHistory } from './historyTestSupport'

setupHistoryTests()

test('shows direct read receipts only on outgoing ordinary messages', async () => {
  const newer = { ...savedMessage, id: 14 }
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2 }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  stubFetch([newer, incoming, savedMessage, system])
  const wrapper = await openHistory()
  const olderReceipt = wrapper.get('[data-message-id="12"] .message-read-receipt')
  const newerReceipt = wrapper.get('[data-message-id="14"] .message-read-receipt')

  expect(wrapper.findAll('.message-read-receipt')).toHaveLength(2)
  expect(olderReceipt.text()).toBe('✓')
  expect(olderReceipt.attributes('aria-label')).toBe('Отправлено')
  expect(newerReceipt.text()).toBe('✓')

  await wrapper.setProps({ groupMaxReadMessageId: 14 })
  expect(olderReceipt.text()).toBe('✓')
  expect(newerReceipt.text()).toBe('✓')

  await wrapper.setProps({ peerLastReadMessageId: 12 })
  expect(olderReceipt.text()).toBe('✓✓')
  expect(olderReceipt.attributes('aria-label')).toBe('Прочитано')
  expect(newerReceipt.text()).toBe('✓')

  await wrapper.setProps({ peerLastReadMessageId: 14 })
  expect(newerReceipt.text()).toBe('✓✓')
  expect(newerReceipt.attributes('aria-label')).toBe('Прочитано')
})

test('shows group read receipts and allows their status to regress when membership changes', async () => {
  const newer = { ...savedMessage, id: 14 }
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2 }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  stubFetch([newer, incoming, savedMessage, system])
  const wrapper = await openHistory(true, 'group')
  const olderReceipt = wrapper.get('[data-message-id="12"] .message-read-receipt')
  const newerReceipt = wrapper.get('[data-message-id="14"] .message-read-receipt')

  await wrapper.setProps({ peerLastReadMessageId: 14 })
  expect(wrapper.findAll('.message-read-receipt')).toHaveLength(2)
  expect(olderReceipt.attributes('aria-label')).toBe('Отправлено')
  expect(newerReceipt.attributes('aria-label')).toBe('Отправлено')

  await wrapper.setProps({ groupMaxReadMessageId: 12 })
  expect(olderReceipt.attributes('aria-label')).toBe('Прочитано')
  expect(newerReceipt.attributes('aria-label')).toBe('Отправлено')

  await wrapper.setProps({ groupMaxReadMessageId: 14 })
  expect(olderReceipt.text()).toBe('✓✓')
  expect(newerReceipt.text()).toBe('✓✓')

  await wrapper.setProps({ groupMaxReadMessageId: 12 })
  expect(olderReceipt.text()).toBe('✓✓')
  expect(newerReceipt.text()).toBe('✓')

  await wrapper.setProps({ groupMaxReadMessageId: undefined })
  expect(olderReceipt.text()).toBe('✓')
  expect(newerReceipt.text()).toBe('✓')
})

test('does not use read markers in saved messages', async () => {
  stubFetch([savedMessage])
  const wrapper = await openHistory(true, 'personal')
  await wrapper.setProps({ peerLastReadMessageId: savedMessage.id, groupMaxReadMessageId: savedMessage.id })

  expect(wrapper.find('.message-read-receipt').exists()).toBe(false)
})

test('opens the group readers list on demand for the author’s message', async () => {
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2 }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  let finishRequest!: (response: Response) => void
  const pendingResponse = new Promise<Response>((resolve) => { finishRequest = resolve })
  const fetchMock = stubFetch([incoming, savedMessage, system]).mockReturnValueOnce(pendingResponse)
  const wrapper = await openHistory(true, 'group')
  expect(wrapper.findAll('.message-readers-button')).toHaveLength(1)
  expect(fetchMock).toHaveBeenCalledTimes(1)

  const button = wrapper.get('.message-readers-button')
  expect(button.attributes('aria-expanded')).toBe('false')
  await button.trigger('click')
  expect(button.attributes('aria-expanded')).toBe('true')
  expect(button.attributes('aria-controls')).toBe('message-readers-12')
  expect(wrapper.get('.message-readers [role="status"]').text()).toBe('Загружаем список…')
  expect(new URL(fetchMock.mock.calls[1][0].url).pathname).toBe('/api/conversations/8/messages/12/readers')

  finishRequest(Response.json([{ user_id: 2, username: 'boris' }, { user_id: 3, username: 'petr' }]))
  await flushPromises()
  expect(wrapper.findAll('.reader-list li').map((item) => item.text())).toEqual(['boris', 'petr'])

  await wrapper.get('.readers-close').trigger('click')
  expect(wrapper.find('.message-readers').exists()).toBe(false)
  expect(button.attributes('aria-expanded')).toBe('false')
})

test.each([
  { status: 404, message: 'Список прочитавших недоступен.' },
  { status: 503, message: 'Не удалось загрузить список прочитавших.' },
])('allows retrying the group readers list after HTTP $status', async ({ status, message }) => {
  stubFetch([savedMessage])
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(Response.json([]))
  const wrapper = await openHistory(true, 'group')
  await wrapper.get('.message-readers-button').trigger('click')
  await flushPromises()
  const panel = wrapper.get('.message-readers')
  expect(panel.get('[role="alert"]').text()).toBe(message)

  await panel.get('button:last-child:not(.readers-close)').trigger('click')
  await flushPromises()
  expect(panel.get('[role="status"]').text()).toBe('Пока никто не прочитал.')
  expect(panel.find('.reader-list').exists()).toBe(false)
})

test('cancels the previous group readers request when another message is selected', async () => {
  const newer = { ...savedMessage, id: 14 }
  let finishRequest!: (response: Response) => void
  const pendingResponse = new Promise<Response>((resolve) => { finishRequest = resolve })
  const fetchMock = stubFetch([newer, savedMessage])
    .mockReturnValueOnce(pendingResponse)
    .mockResolvedValueOnce(Response.json([{ user_id: 3, username: 'petr' }]))
  const wrapper = await openHistory(true, 'group')

  await wrapper.get('[data-readers-button="12"]').trigger('click')
  await wrapper.get('[data-readers-button="14"]').trigger('click')
  await flushPromises()
  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  expect(wrapper.find('#message-readers-12').exists()).toBe(false)
  expect(wrapper.get('#message-readers-14 .reader-list').text()).toBe('petr')

  finishRequest(Response.json([{ user_id: 2, username: 'boris' }]))
  await flushPromises()
  expect(wrapper.get('#message-readers-14 .reader-list').text()).toBe('petr')

  await wrapper.setProps({ isVisible: false })
  expect(wrapper.find('.message-readers').exists()).toBe(false)
})

test('refreshes an open readers list without showing a stale response or hiding current readers while loading', async () => {
  let finishRequest!: (response: Response) => void
  const pendingResponse = new Promise<Response>((resolve) => { finishRequest = resolve })
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json([{ user_id: 2, username: 'boris' }]))
    .mockReturnValueOnce(pendingResponse)
    .mockResolvedValueOnce(Response.json([{ user_id: 3, username: 'petr' }]))
  const wrapper = await openHistory(true, 'group')
  await wrapper.get('.message-readers-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('.reader-list').text()).toBe('boris')

  await wrapper.setProps({ listRevision: 1 })
  expect(wrapper.get('.reader-list').text()).toBe('boris')

  await wrapper.setProps({ listRevision: 2 })
  await flushPromises()
  expect(fetchMock.mock.calls[2][0].signal.aborted).toBe(true)
  expect(wrapper.get('.reader-list').text()).toBe('petr')

  finishRequest(Response.json([{ user_id: 2, username: 'boris' }]))
  await flushPromises()
  expect(wrapper.get('.reader-list').text()).toBe('petr')
})

test('cancels a pending group readers request when the author closes the list', async () => {
  const fetchMock = stubFetch([savedMessage]).mockReturnValueOnce(new Promise<Response>(() => {}))
  const wrapper = await openHistory(true, 'group')
  const button = wrapper.get('.message-readers-button')
  await button.trigger('click')
  await button.trigger('keydown', { key: 'Escape' })

  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  expect(wrapper.find('.message-readers').exists()).toBe(false)
})

test('emits session expiration when the group readers request returns HTTP 401', async () => {
  stubFetch([savedMessage]).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openHistory(true, 'group')
  await wrapper.get('.message-readers-button').trigger('click')
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('advances to the newest visible message after an in-flight request', async () => {
  stubVisibleMessages()
  const streams = stubEventSource()
  let confirmMark: (() => void) | undefined
  const pendingMark = new Promise<Response>((resolve) => {
    confirmMark = () => resolve(new Response(null, { status: 204 }))
  })
  const markRead = vi.fn<(request: Request) => Promise<Response>>(savedReadMarker)
    .mockReturnValueOnce(pendingMark)
  stubFetch([incomingForReading], null, markRead)
    .mockResolvedValueOnce(Response.json({ messages: [{ ...incomingForReading, id: 13 }], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [{ ...incomingForReading, id: 14 }], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  await openHistory()
  const [stream] = streams

  const [request] = markRead.mock.calls[0]
  expect(request.method).toBe('PUT')
  expect(new URL(request.url).pathname).toBe('/api/conversations/8/messages/read-marker')
  expect(await request.json()).toEqual({ message_id: 12 })
  for (let index = 0; index < 2; index++) {
    stream.dispatchEvent(new Event('messages_changed'))
    await flushPromises()
  }
  expect(markRead).toHaveBeenCalledTimes(1)

  confirmMark?.()
  await flushPromises()
  expect(await markRead.mock.calls[1][0].json()).toEqual({ message_id: 14 })
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(markRead).toHaveBeenCalledTimes(2)
})

test('waits for a loaded message to enter the scroller before marking it', async () => {
  let latestVisibleId = 12
  stubVisibleMessages((id) => id <= latestVisibleId)
  const markRead = vi.fn<(request: Request) => Promise<Response>>(savedReadMarker)
  stubFetch([{ ...incomingForReading, id: 13 }, incomingForReading], null, markRead)
  const wrapper = await openHistory()

  expect(markRead).toHaveBeenCalledOnce()
  expect(await markRead.mock.calls[0][0].json()).toEqual({ message_id: 12 })

  latestVisibleId = 13
  await wrapper.get('.history-body').trigger('scroll')
  await flushPromises()

  expect(markRead).toHaveBeenCalledTimes(2)
  expect(await markRead.mock.calls[1][0].json()).toEqual({ message_id: 13 })
})

test('waits until both the page and the history pane are visible before marking', async () => {
  stubVisibleMessages()
  const pageVisibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  const markRead = vi.fn(savedReadMarker)
  stubFetch([incomingForReading], null, markRead)
  const wrapper = await openHistory(false)
  expect(markRead).not.toHaveBeenCalled()

  pageVisibility.mockReturnValue('visible')
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(markRead).not.toHaveBeenCalled()

  await wrapper.setProps({ isVisible: true })
  await flushPromises()
  expect(markRead).toHaveBeenCalledTimes(1)
})

test('allows retrying a failed read marker without reloading history', async () => {
  stubVisibleMessages()
  const markRead = vi.fn<(request: Request) => Promise<Response>>(savedReadMarker)
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
  const fetchHistory = stubFetch([incomingForReading], null, markRead)
  const wrapper = await openHistory()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось отметить переписку прочитанной.')

  await wrapper.get('.history-body button[type="button"]').trigger('click')
  await flushPromises()

  expect(markRead).toHaveBeenCalledTimes(2)
  expect(await markRead.mock.calls[1][0].json()).toEqual({ message_id: 12 })
  expect(fetchHistory).toHaveBeenCalledOnce()
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('reports an expired session when the read marker returns 401', async () => {
  stubVisibleMessages()
  const markRead = vi.fn(savedReadMarker).mockResolvedValueOnce(new Response(null, { status: 401 }))
  stubFetch([incomingForReading], null, markRead)
  const wrapper = await openHistory()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
  expect(markRead).toHaveBeenCalledOnce()
})
