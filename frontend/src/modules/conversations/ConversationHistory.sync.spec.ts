import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import { h, ref } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import { currentUser } from '../../test/currentUser'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, draft, savedMessage, editedMessage, savedReadMarker, stubVisibleMessages, stubFetch, historyProps, openHistory } from './historyTestSupport'

setupHistoryTests()

test('catches up from the initial history on stream open and follows the next cursor', async () => {
  const streams = stubEventSource()
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 13, text: 'Первое новое' }],
      next_cursor: 13,
    }))
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 14, text: 'Второе новое' }],
      next_cursor: null,
    }))
    .mockResolvedValueOnce(Response.json({
      messages: [savedMessage, { ...savedMessage, id: 13, text: 'Первое новое' }, { ...savedMessage, id: 14, text: 'Второе новое' }],
      next_cursor: null,
    }))
  const visible = ref(true)
  const wrapper = mount({
    setup: () => () => visible.value
      ? h(ConversationHistory, { ...historyProps, conversationType: 'direct', isVisible: true })
      : null,
  })
  const stream = streams[0]
  expect(stream.url).toBe('/api/conversations/8/events')
  stream.dispatchEvent(new Event('open'))
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=12', '?after_id=13', '?after_id=11',
  ])
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    draft.trim(), 'Первое новое', 'Второе новое',
  ])
  visible.value = false
  await flushPromises()
  expect(stream.close).toHaveBeenCalledTimes(1)
})

test('reconciles deletions signalled while the initial history is loading', async () => {
  const streams = stubEventSource()
  let finishInitial!: (response: Response) => void
  const initial = new Promise<Response>((resolve) => { finishInitial = resolve })
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(initial)
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true },
  })
  streams[0].dispatchEvent(new Event('messages_deleted'))
  streams[0].dispatchEvent(new Event('messages_deleted'))
  expect(fetchMock).toHaveBeenCalledOnce()

  finishInitial(Response.json({ messages: [savedMessage], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(new URL(fetchMock.mock.calls[1][0].url).search).toBe('?after_id=11')
  expect(wrapper.find('.message').exists()).toBe(false)
  expect(wrapper.get('.history-empty').text()).toBe('В этой переписке пока нет сообщений.')
})

test('reconciles edits signalled while the initial history is loading', async () => {
  const streams = stubEventSource()
  let finishInitial!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise((resolve) => { finishInitial = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [editedMessage], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true },
  })
  streams[0].dispatchEvent(new Event('messages_edited'))
  expect(fetchMock).toHaveBeenCalledOnce()
  finishInitial(Response.json({ messages: [savedMessage], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
})

test('combines deletion signals during reconciliation and preserves the catch-up cursor after all cached messages are removed', async () => {
  const streams = stubEventSource()
  const newest = { ...savedMessage, id: 13 }
  const next = { ...savedMessage, id: 14, text: 'Новое сообщение' }
  let finishReconciliation!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finishReconciliation = resolve })
  const fetchMock = stubFetch([newest, savedMessage])
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [next], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue('Черновик')
  streams[0].dispatchEvent(new Event('messages_deleted'))
  streams[0].dispatchEvent(new Event('messages_deleted'))
  streams[0].dispatchEvent(new Event('messages_deleted'))
  expect(fetchMock).toHaveBeenCalledTimes(2)

  finishReconciliation(Response.json({ messages: [newest], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=11', '?after_id=12',
  ])
  expect(wrapper.find('.message').exists()).toBe(false)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')

  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(new URL(fetchMock.mock.calls[3][0].url).search).toBe('?after_id=13')
  expect(wrapper.get('.message-text').text()).toBe(next.text)
})

test('a stream signal reads past the last history cursor without duplicating a sent message', async () => {
  stubVisibleMessages()
  const streams = stubEventSource()
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2, sender_username: 'boris', text: 'Входящее' }
  const sent = { ...savedMessage, id: 14, text: 'Исходящее' }
  const markRead = vi.fn<(request: Request) => Promise<Response>>(savedReadMarker)
  const fetchMock = stubFetch([savedMessage], null, markRead)
    .mockImplementationOnce(async (request) => Response.json({
      ...sent, client_message_id: (await request.json()).client_message_id,
    }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ messages: [incoming, sent], next_cursor: null }))
  const wrapper = await openHistory(true, 'group')
  await wrapper.get('textarea').setValue(sent.text)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(markRead).not.toHaveBeenCalled()
  expect(wrapper.findAll('.message-author').map((item) => item.text())).toEqual([currentUser.username])

  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()

  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=12')
  expect(await markRead.mock.calls[0][0].json()).toEqual({ message_id: 13 })
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    draft.trim(), 'Входящее', 'Исходящее',
  ])
  expect(wrapper.findAll('.message-author').map((item) => item.text())).toEqual([
    currentUser.username, 'boris', currentUser.username,
  ])
})

test('reads new messages and applies edits and deletions missed during a reconnect', async () => {
  const streams = stubEventSource()
  const beforeReconnect = { ...savedMessage, id: 13, text: 'До разрыва' }
  const afterReconnect = { ...savedMessage, id: 14, text: 'Во время разрыва' }
  const edited = { ...beforeReconnect, text: 'Изменено во время разрыва', edited_at: editedMessage.edited_at }
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({
      messages: [beforeReconnect],
      next_cursor: null,
    }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage, beforeReconnect], next_cursor: null }))
    .mockResolvedValueOnce(Response.json(currentUser))
    .mockResolvedValueOnce(Response.json({
      messages: [afterReconnect],
      next_cursor: null,
    }))
    .mockResolvedValueOnce(Response.json({ messages: [edited, afterReconnect], next_cursor: null }))
  const wrapper = await openHistory()
  const [stream] = streams
  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  stream.dispatchEvent(new Event('error'))
  await flushPromises()
  stream.dispatchEvent(new Event('open'))
  await flushPromises()

  const paths = fetchMock.mock.calls.map(([request]) => new URL(request.url))
  expect(paths[3].pathname).toBe('/api/users/me')
  expect(paths[4].search).toBe('?after_id=13')
  expect(paths[5].search).toBe('?after_id=11')
  expect(streams).toHaveLength(1)
  expect(wrapper.emitted('session-expired')).toBeUndefined()
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    'Изменено во время разрыва', 'Во время разрыва',
  ])
  expect(wrapper.get('[data-message-id="13"] .message-edited-indicator').text()).toBe('изменено')
})

test('checks the session once for concurrent stream errors and closes the stream on HTTP 401', async () => {
  const streams = stubEventSource()
  const fetchMock = stubFetch().mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openHistory()
  const [stream] = streams

  stream.dispatchEvent(new Event('error'))
  stream.dispatchEvent(new Event('error'))
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(new URL(fetchMock.mock.calls[1][0].url).pathname).toBe('/api/users/me')
  expect(stream.close).toHaveBeenCalledTimes(1)
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('allows reconnecting a closed stream when the session check is unavailable', async () => {
  const streams = stubEventSource()
  const fetchMock = stubFetch([savedMessage])
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
  const wrapper = await openHistory()
  streams[0].readyState = EventSource.CLOSED
  streams[0].dispatchEvent(new Event('error'))
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toBeUndefined()
  expect(wrapper.get('[role="status"]').text()).toBe('Поток новых сообщений закрыт.')
  await wrapper.get('.history-body button[type="button"]').trigger('click')
  expect(streams).toHaveLength(2)
  streams[1].dispatchEvent(new Event('open'))
  await flushPromises()

  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=12')
  expect(new URL(fetchMock.mock.calls[3][0].url).search).toBe('?after_id=11')
  expect(wrapper.find('[role="status"]').exists()).toBe(false)
})
