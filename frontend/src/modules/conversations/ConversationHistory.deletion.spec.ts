import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import type { ConversationMessage } from './messagesApi'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, savedMessage, editedMessage, stubFetch, historyProps, openHistory } from './historyTestSupport'

setupHistoryTests()

test.each(['direct', 'group', 'personal'] as const)('offers deletion only for own ordinary messages in %s history', async (conversationType) => {
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2 }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  const fetchMock = stubFetch([incoming, savedMessage, system])
  const wrapper = await openHistory(true, conversationType)

  expect(wrapper.findAll('.message-delete-button')).toHaveLength(1)
  const button = wrapper.get('.message-delete-button')
  expect(button.attributes('data-delete-message-id')).toBe('12')
  await button.trigger('click')
  expect(wrapper.get('dialog').attributes('open')).toBeDefined()
  await wrapper.get('dialog button[type="button"]').trigger('click')
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.findAll('.message')).toHaveLength(3)
  expect(fetchMock).toHaveBeenCalledOnce()
})

test.each([
  { type: 'direct', scope: 'self' },
  { type: 'group', scope: 'all' },
  { type: 'personal', scope: 'all' },
] as const)('deletes the confirmed message with scope $scope in $type history', async ({ type, scope }) => {
  let confirmDelete!: (response: Response) => void
  const pendingResponse = new Promise<Response>((resolve) => { confirmDelete = resolve })
  const retained = { ...savedMessage, id: 11, text: 'Предыдущее сообщение' }
  const fetchMock = stubFetch([savedMessage, retained]).mockReturnValueOnce(pendingResponse)
  const wrapper = await openHistory(true, type)
  await wrapper.get('textarea').setValue('Черновик')
  await wrapper.get('[data-delete-message-id="12"]').trigger('click')
  if (type !== 'personal' && scope === 'all') {
    await wrapper.get('dialog input[value="all"]').setValue(true)
  }
  await wrapper.get('dialog form').trigger('submit')
  await wrapper.get('dialog form').trigger('submit')
  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('DELETE')
  expect(new URL(request.url).pathname).toBe('/api/conversations/8/messages/12')
  expect(new URL(request.url).search).toBe(`?scope=${scope}`)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
  expect(wrapper.get('dialog button[type="submit"]').attributes('disabled')).toBeDefined()

  confirmDelete(new Response(null, { status: 204 }))
  await flushPromises()
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(false)
  expect(wrapper.get('.message-text').text()).toBe(retained.text)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test.each([
  { status: 400, message: 'Не удалось удалить сообщение в выбранном режиме.' },
  { status: 403, message: 'Сообщение недоступно для удаления.' },
  { status: 404, message: 'Сообщение недоступно для удаления.' },
  { status: 503, message: 'Не удалось подтвердить удаление. Попробуйте ещё раз.' },
])('keeps the message and allows retrying deletion after HTTP $status', async ({ status, message }) => {
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openHistory()
  await wrapper.get('.message-delete-button').trigger('click')
  await wrapper.get('dialog input[value="all"]').setValue(true)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('dialog [role="alert"]').text()).toBe(message)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
  expect(wrapper.get('dialog button[type="submit"]').attributes('disabled')).toBeUndefined()

  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(fetchMock.mock.calls[2][0].url).toBe(fetchMock.mock.calls[1][0].url)
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.find('.message').exists()).toBe(false)
  expect(wrapper.get('.history-empty').text()).toBe('В этой переписке пока нет сообщений.')
})

test('reports an expired session when deleting a message', async () => {
  stubFetch([savedMessage]).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openHistory()
  await wrapper.get('.message-delete-button').trigger('click')
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
})

test('closes the readers list for a deleted group message', async () => {
  stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json([{ user_id: 2, username: 'boris' }]))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openHistory(true, 'group')
  await wrapper.get('.message-readers-button').trigger('click')
  await flushPromises()
  expect(wrapper.find('.message-readers').exists()).toBe(true)
  await wrapper.get('.message-delete-button').trigger('click')
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.find('.message-readers').exists()).toBe(false)
  expect(wrapper.find('.message').exists()).toBe(false)
})

test('does not restore a locally deleted message from an in-flight history response', async () => {
  const streams = stubEventSource()
  const sent = { ...savedMessage, id: 13, text: 'Новое сообщение' }
  let finishHistory!: (response: Response) => void
  const pendingHistory = new Promise<Response>((resolve) => { finishHistory = resolve })
  const fetchMock = stubFetch([savedMessage])
    .mockImplementationOnce(async (request) => Response.json({
      ...sent, client_message_id: (await request.json()).client_message_id,
    }, { status: 201 }))
    .mockReturnValueOnce(pendingHistory)
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(sent.text)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=12')
  await wrapper.get('[data-delete-message-id="13"]').trigger('click')
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  finishHistory(Response.json({ messages: [sent], next_cursor: null }))
  await flushPromises()

  expect(wrapper.find('[data-message-id="13"]').exists()).toBe(false)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
})

test('refreshes only loaded history, moves the unread boundary and preserves the older cursor and draft', async () => {
  const streams = stubEventSource()
  const incoming = { ...savedMessage, id: 12, sender_user_id: 2, text: 'Удалённое непрочитанное' }
  const own = { ...savedMessage, id: 13, text: 'Исходящее' }
  const nextUnread = { ...incoming, id: 14, text: 'Следующее непрочитанное' }
  const older = { ...own, id: 11, text: 'Более раннее сообщение' }
  const fetchMock = stubFetch([nextUnread, own, incoming], 12)
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [own, nextUnread], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true, firstUnreadMessageId: 12 },
  })
  await flushPromises()
  await wrapper.get('textarea').setValue('Черновик')
  expect(wrapper.get('.unread-messages-divider').attributes('data-unread-message-id')).toBe('12')
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(wrapper.findAll('.message').map((item) => item.attributes('data-message-id'))).toEqual(['13', '14'])
  expect(wrapper.get('.unread-messages-divider').attributes('data-unread-message-id')).toBe('14')
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=14', '?after_id=14', '?after_id=11',
  ])

  await wrapper.get('.load-older-messages').trigger('click')
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[4][0].url).search).toBe('?before_id=12')
  expect(wrapper.findAll('.message').map((item) => item.attributes('data-message-id'))).toEqual(['11', '13', '14'])
})

test('does not apply partial reconciliation when a subsequent page fails', async () => {
  const streams = stubEventSource()
  const middle = { ...savedMessage, id: 13 }
  const latest = { ...savedMessage, id: 15 }
  const editedMiddle = { ...middle, text: 'Изменение', edited_at: editedMessage.edited_at }
  const editedLatest = { ...latest, text: 'Обновлённое сообщение', edited_at: editedMessage.edited_at }
  const fetchMock = stubFetch([latest, middle, savedMessage])
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [editedMiddle], next_cursor: 13 }))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [editedLatest], next_cursor: null }))
  const wrapper = await openHistory()
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось обновить историю. Попробуйте ещё раз.')
  expect(wrapper.findAll('.message').map((item) => item.attributes('data-message-id'))).toEqual(['12', '13', '15'])
  expect(wrapper.get('[data-message-id="13"] .message-text').text()).toBe(middle.text.trim())
  expect(wrapper.find('.message-edited-indicator').exists()).toBe(false)
  expect(new URL(fetchMock.mock.calls[4][0].url).search).toBe('?after_id=14')

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.findAll('.message').map((item) => item.attributes('data-message-id'))).toEqual(['15'])
  expect(wrapper.get('.message-text').text()).toBe(editedLatest.text)
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('rechecks older messages returned by a request started before reconciliation', async () => {
  const streams = stubEventSource()
  let finishOlder!: (response: Response) => void
  const pendingOlder = new Promise<Response>((resolve) => { finishOlder = resolve })
  const older = { ...savedMessage, id: 11 }
  const fetchMock = stubFetch([savedMessage], savedMessage.id)
    .mockReturnValueOnce(pendingOlder)
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('.load-older-messages').trigger('click')
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  finishOlder(Response.json({ messages: [older], next_cursor: null }))
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[5][0].url).search).toBe('?after_id=10')
  expect(wrapper.findAll('.message').map((item) => item.attributes('data-message-id'))).toEqual(['12'])
})

test('recalculates the new message count and keeps the scroll anchor after reconciliation', async () => {
  const streams = stubEventSource()
  const first = { ...savedMessage, id: 12 }
  const earlier = { ...savedMessage, id: 10 }
  const retained = { ...savedMessage, id: 11 }
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2, text: 'Первое новое' }
  const latest = { ...incoming, id: 14, text: 'Второе новое' }
  stubFetch([first, retained, earlier])
    .mockResolvedValueOnce(Response.json({ messages: [incoming, latest], next_cursor: null }))
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [earlier, retained, latest], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  Object.defineProperty(history.element, 'scrollHeight', { value: 800 })
  Object.defineProperty(history.element, 'clientHeight', { value: 200 })
  history.element.scrollTop = 300
  await history.trigger('scroll')
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('2')

  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const rows = [...history.element.querySelectorAll('[data-message-id]')]
    const index = rows.indexOf(this)
    return index >= 0 ? new DOMRect(0, index * 100 - history.element.scrollTop, 100, 100) : new DOMRect(0, 0, 100, 200)
  })
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(wrapper.get('.new-message-count').text()).toBe('1')
  expect(wrapper.get('.new-messages-divider').element.nextElementSibling?.getAttribute('data-message-id')).toBe('14')
  expect(history.element.scrollTop).toBe(100)
})

test('reconciles a deletion event before the local delete request completes', async () => {
  const streams = stubEventSource()
  let finishDelete!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finishDelete = resolve })
  const fetchMock = stubFetch([savedMessage])
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('.message-delete-button').trigger('click')
  await wrapper.get('dialog form').trigger('submit')
  streams[0].dispatchEvent(new Event('messages_deleted'))
  await flushPromises()
  expect(wrapper.find('.message').exists()).toBe(false)
  expect(wrapper.find('dialog').exists()).toBe(false)

  finishDelete(new Response(null, { status: 204 }))
  await flushPromises()
  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'DELETE', 'GET'])
  expect(wrapper.find('.message').exists()).toBe(false)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('reports session expiry during deletion synchronization', async () => {
  const streams = stubEventSource()
  stubFetch([savedMessage]).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openHistory()
  streams[0].dispatchEvent(new Event('messages_deleted'))
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(true)
})
