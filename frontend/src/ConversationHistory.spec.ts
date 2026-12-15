import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { h, ref } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import type { ConversationMessage } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const draft = ' Привет!\nКак дела? '
const savedMessage = {
  id: 12,
  conversation_id: 8,
  sender_user_id: 1,
  kind: 'sent',
  text: draft,
  created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage

function stubFetch(messages: ConversationMessage[] = [], nextCursor: number | null = null) {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages, next_cursor: nextCursor }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function openHistory() {
  const wrapper = mount(ConversationHistory, { props: { conversationId: 8, title: 'Алиса' } })
  await flushPromises()
  return wrapper
}

function stubEventSource() {
  const streams: FakeEventSource[] = []
  class FakeEventSource extends EventTarget {
    static readonly CLOSED = 2
    readyState = 0
    close = vi.fn(() => {
      this.readyState = FakeEventSource.CLOSED
    })

    constructor(readonly url: string) {
      super()
      streams.push(this)
    }
  }

  vi.stubGlobal('EventSource', FakeEventSource)
  return streams
}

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
  const visible = ref(true)
  const wrapper = mount({
    setup: () => () => visible.value ? h(ConversationHistory, { conversationId: 8, title: 'Алиса' }) : null,
  })
  const stream = streams[0]
  expect(stream.url).toBe('/api/conversations/8/events')
  stream.dispatchEvent(new Event('open'))
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=12', '?after_id=13',
  ])
  expect(wrapper.findAll('li').map((item) => item.text())).toEqual([
    draft.trim(), 'Первое новое', 'Второе новое',
  ])
  visible.value = false
  await flushPromises()
  expect(stream.close).toHaveBeenCalledTimes(1)
})

test('a stream signal reads past the last history cursor without duplicating a sent message', async () => {
  const streams = stubEventSource()
  const incoming = { ...savedMessage, id: 13, text: 'Входящее' }
  const sent = { ...savedMessage, id: 14, text: 'Исходящее' }
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json(sent, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ messages: [incoming, sent], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(sent.text)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()

  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=12')
  expect(wrapper.findAll('li').map((item) => item.text())).toEqual([
    draft.trim(), 'Входящее', 'Исходящее',
  ])
})

test('reads messages missed during a reconnect without waiting for a change event', async () => {
  const streams = stubEventSource()
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 13, text: 'До разрыва' }],
      next_cursor: null,
    }))
    .mockResolvedValueOnce(Response.json({ username: 'alice' }))
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 14, text: 'Во время разрыва' }],
      next_cursor: null,
    }))
  const wrapper = await openHistory()
  const [stream] = streams
  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  stream.dispatchEvent(new Event('error'))
  await flushPromises()
  stream.dispatchEvent(new Event('open'))
  await flushPromises()

  const paths = fetchMock.mock.calls.map(([request]) => new URL(request.url))
  expect(paths[2].pathname).toBe('/api/users/me')
  expect(paths[3].search).toBe('?after_id=13')
  expect(streams).toHaveLength(1)
  expect(wrapper.emitted('session-expired')).toBeUndefined()
  expect(wrapper.findAll('li').map((item) => item.text())).toEqual([
    draft.trim(), 'До разрыва', 'Во время разрыва',
  ])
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
  const wrapper = await openHistory()
  streams[0].readyState = EventSource.CLOSED
  streams[0].dispatchEvent(new Event('error'))
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toBeUndefined()
  expect(wrapper.get('[role="status"]').text()).toBe('Поток новых сообщений закрыт.')
  await wrapper.get('button[type="button"]').trigger('click')
  expect(streams).toHaveLength(2)
  streams[1].dispatchEvent(new Event('open'))
  await flushPromises()

  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=12')
  expect(wrapper.find('[role="status"]').exists()).toBe(false)
})

test('shows the saved message and clears the draft after the server confirms the send', async () => {
  let confirmSend: (response: Response) => void = () => {
    throw new Error('Send response is not pending')
  }
  const pendingResponse = new Promise<Response>((resolve) => {
    confirmSend = resolve
  })
  const fetchMock = stubFetch().mockReturnValueOnce(pendingResponse)
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)

  await wrapper.get('form').trigger('submit')
  await wrapper.get('form').trigger('submit')

  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.url).toBe(`${window.location.origin}/api/conversations/8/messages`)
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ text: draft })
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.find('li').exists()).toBe(false)

  confirmSend(Response.json(savedMessage, { status: 201 }))
  await flushPromises()

  expect(wrapper.get('li').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe('')
})

test('can refresh history without losing the draft when the send response is lost', async () => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(fetchMock).toHaveBeenCalledTimes(2)

  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET'])
  expect(wrapper.get('li').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe(draft)
})

test.each([
  { status: 400, message: 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.' },
  { status: 404, message: 'Переписка недоступна.' },
])('keeps the draft and displays an error on HTTP $status', async ({ status, message }) => {
  stubFetch().mockResolvedValueOnce(new Response(null, { status }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.get('textarea').element.value).toBe(draft)
})

test('prepends older messages using each returned cursor until the history ends', async () => {
  const fetchMock = stubFetch([{ ...savedMessage, text: 'Четвёртое' }], 12)
    .mockResolvedValueOnce(Response.json({
      messages: [
        { ...savedMessage, id: 11, text: 'Третье' },
        { ...savedMessage, id: 10, text: 'Второе' },
      ],
      next_cursor: 10,
    }))
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 9, text: 'Первое' }],
      next_cursor: null,
    }))
  const wrapper = await openHistory()

  for (let page = 0; page < 2; page++) {
    await wrapper.get('button[type="button"]').trigger('click')
    await flushPromises()
  }

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=10',
  ])
  expect(wrapper.findAll('li').map((item) => item.text())).toEqual([
    'Первое',
    'Второе',
    'Третье',
    'Четвёртое',
  ])
  expect(wrapper.find('button[type="button"]').exists()).toBe(false)
})

test('keeps visible messages and retries the same cursor after an older page fails', async () => {
  const fetchMock = stubFetch([savedMessage], savedMessage.id)
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  const wrapper = await openHistory()

  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить более ранние сообщения.')
  expect(wrapper.get('li').element.textContent?.trim()).toBe(draft.trim())

  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=12',
  ])
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('li').element.textContent?.trim()).toBe(draft.trim())
})
