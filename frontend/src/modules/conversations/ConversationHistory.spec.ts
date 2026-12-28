import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, expect, test, vi } from 'vitest'
import { h, ref } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import * as conversationApi from './messagesApi'
import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'
import { currentUser } from '../../test/currentUser'
import { stubEventSource } from '../../test/stubEventSource'
import { stubDialog } from '../../test/stubDialog'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())
afterEach(() => vi.restoreAllMocks())
let restoreDialog: () => void
beforeAll(() => { restoreDialog = stubDialog() })
afterAll(() => restoreDialog())

const draft = ' Привет!\nКак дела? '
const savedMessage = {
  id: 12,
  conversation_id: 8,
  sender_user_id: 1,
  kind: 'sent',
  text: draft,
  created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage
const editedMessage = {
  ...savedMessage,
  client_message_id: '98b70985-cc56-4df5-b39f-b951a9976712',
  text: ' Исправленный текст ',
  edited_at: '2026-12-15T10:05:00Z',
}
const messageImageFile = {
  id: 21,
  filename: 'photo.png',
  size: 128,
  mime_type: 'image/png',
  metadata: { image_width: 256, image_height: 128 },
}

const savedReadMarker = () => Promise.resolve(new Response(null, { status: 204 }))
const incomingForReading = { ...savedMessage, sender_user_id: 2 }

function stubVisibleMessages(isVisible = (_id: number) => true) {
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
    queueMicrotask(() => callback(0))
    return 1
  })
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(200)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const id = this.dataset.readableMessageId
    return new DOMRect(0, id && !isVisible(Number(id)) ? 250 : 0, 100, 40)
  })
}

function stubFetch(
  messages: ConversationMessage[] = [],
  nextCursor: number | null = null,
  saveReadMarker: (request: Request) => Promise<Response> = savedReadMarker,
) {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages, next_cursor: nextCursor }))
  vi.stubGlobal('fetch', (request: Request) =>
    new URL(request.url).pathname.endsWith('/read-marker')
      ? saveReadMarker(request)
      : fetchMock(request),
  )
  return fetchMock
}

const historyProps = {
  conversationId: 8,
  currentUserId: currentUser.id,
  currentUsername: currentUser.username,
  title: 'Алиса',
}

async function openHistory(isVisible = true, conversationType: ConversationSummary['type'] = 'direct') {
  const wrapper = mount(ConversationHistory, { props: { ...historyProps, conversationType, isVisible } })
  await flushPromises()
  return wrapper
}

async function selectMessageFile(wrapper: Awaited<ReturnType<typeof openHistory>>, file: File) {
  const input = wrapper.get<HTMLInputElement>('.message-file-picker input[type="file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change')
}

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

test('distinguishes incoming, outgoing, and system messages', async () => {
  const incoming = { ...savedMessage, id: 11, sender_user_id: 2, sender_username: 'boris', text: 'Входящее' }
  const system = { ...savedMessage, id: 10, kind: 'joined_by_link', text: 'Участник вступил в группу' } satisfies ConversationMessage
  stubFetch([savedMessage, incoming, system])
  const wrapper = await openHistory()

  const [notice, received, sent] = wrapper.findAll('.message')
  expect(notice.classes()).toContain('message-system')
  expect(notice.find('time').exists()).toBe(false)
  expect(received.classes()).not.toContain('message-outgoing')
  expect(sent.classes()).toContain('message-outgoing')
  expect(sent.get('time').attributes('datetime')).toBe(savedMessage.created_at)
  expect(notice.find('.message-author').exists()).toBe(false)
  expect(received.get('.message-author').text()).toBe('boris')
  expect(sent.get('.message-author').text()).toBe(currentUser.username)
})

test.each(['direct', 'group', 'personal'] as const)('displays images with and without captions in %s history', async (type) => {
  const captioned = {
    ...savedMessage,
    id: 13,
    sender_user_id: type === 'personal' ? currentUser.id : 2,
    text: 'Фото с прогулки',
    file: messageImageFile,
  }
  const imageOnly = { ...savedMessage, id: 14, text: '', file: { ...messageImageFile, id: 22 } }
  stubFetch([imageOnly, captioned, savedMessage])
  const wrapper = await openHistory(true, type)

  const text = wrapper.get('[data-message-id="12"]')
  expect(text.find('.message-image').exists()).toBe(false)
  expect(text.get('.message-text').text()).toBe(draft.trim())

  const withCaption = wrapper.get('[data-message-id="13"]')
  expect(withCaption.get('img').attributes('src')).toBe('/api/conversations/8/messages/13/files/21')
  expect(withCaption.get('.message-text').text()).toBe(captioned.text)
  expect(withCaption.get('.message-image-download').attributes('download')).toBe(messageImageFile.filename)

  const withoutCaption = wrapper.get('[data-message-id="14"]')
  expect(withoutCaption.get('img').attributes('src')).toBe('/api/conversations/8/messages/14/files/22')
  expect(withoutCaption.find('.message-text').exists()).toBe(false)
  expect(withoutCaption.get('time').attributes('datetime')).toBe(imageOnly.created_at)
  expect(withoutCaption.find('.message-edit-button').exists()).toBe(true)
  expect(withoutCaption.find('.message-delete-button').exists()).toBe(true)
})

test('preserves the position of an image without a caption when older messages are loaded', async () => {
  const imageOnly = { ...savedMessage, text: '', file: messageImageFile }
  const older = { ...savedMessage, id: 11, text: 'Ранее отправленное сообщение' }
  stubFetch([imageOnly], imageOnly.id)
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  Object.defineProperties(history.element, {
    scrollHeight: { value: 800 },
    clientHeight: { value: 200 },
  })
  const image = wrapper.get('.message-image')
  vi.spyOn(image.element, 'getBoundingClientRect').mockImplementation(() => new DOMRect(
    0, wrapper.find('[data-message-id="11"]').exists() ? 200 : 100, 256, 128,
  ))
  history.element.scrollTop = 100
  await history.trigger('scroll')

  await wrapper.get('.load-older-messages').trigger('click')
  await flushPromises()

  expect(history.element.scrollTop).toBe(200)
  expect(wrapper.findAll('[data-message-id]').map((item) => item.attributes('data-message-id'))).toEqual(['11', '12'])
  expect(wrapper.get('[data-message-id="12"] .message-image').element).toBe(image.element)
})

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

test.each(['direct', 'group', 'personal'] as const)('shows edit indicators next to the original time in %s history', async (conversationType) => {
  const editedAt = '2026-12-15T10:05:00Z'
  const edited = { ...savedMessage, id: 14, edited_at: editedAt }
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2, edited_at: editedAt }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  const messages = conversationType === 'personal' ? [edited, savedMessage] : [edited, incoming, savedMessage, system]
  stubFetch(messages)
  const wrapper = await openHistory(true, conversationType)

  const editedMessages = conversationType === 'personal' ? [edited] : [edited, incoming]
  for (const message of editedMessages) {
    const timestamp = wrapper.get(`[data-message-id="${message.id}"] .message-timestamp`)
    expect(timestamp.get('.message-edited-indicator').text()).toBe('изменено')
    expect(timestamp.get('time').attributes('datetime')).toBe(message.created_at)
  }
  expect(wrapper.findAll('.message-edited-indicator')).toHaveLength(editedMessages.length)
  expect(wrapper.get('[data-message-id="12"]').find('.message-edited-indicator').exists()).toBe(false)
  if (conversationType !== 'personal') {
    expect(wrapper.get('[data-message-id="11"]').find('.message-edited-indicator').exists()).toBe(false)
  }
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

test.each(['direct', 'group', 'personal'] as const)('offers editing only for own ordinary messages in %s history', async (type) => {
  const incoming = { ...savedMessage, id: 13, sender_user_id: 2 }
  const system = { ...savedMessage, id: 11, kind: 'joined_by_link' } satisfies ConversationMessage
  const fetchMock = stubFetch([incoming, savedMessage, system])
  const wrapper = await openHistory(true, type)
  await wrapper.get('textarea').setValue('Черновик')
  expect(wrapper.findAll('.message-edit-button')).toHaveLength(1)
  await wrapper.get('[data-edit-message-id="12"]').trigger('click')
  expect(wrapper.get<HTMLTextAreaElement>('dialog textarea').element.value).toBe(savedMessage.text)
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog button[type="button"]').trigger('click')
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.get('[data-message-id="12"] .message-text').text()).toBe(savedMessage.text.trim())
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledOnce()
})

test.each(['direct', 'group', 'personal'] as const)('updates the existing message after a confirmed edit in %s history', async (type) => {
  let finishEdit!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finishEdit = resolve })
  const fetchMock = stubFetch([savedMessage]).mockReturnValueOnce(pending)
  const wrapper = await openHistory(true, type)
  await wrapper.get('textarea').setValue('Черновик')
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await wrapper.get('dialog form').trigger('submit')
  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('PATCH')
  expect(new URL(request.url).pathname).toBe('/api/conversations/8/messages/12')
  expect(await request.json()).toEqual({ text: editedMessage.text })
  expect(wrapper.get('dialog button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('.message-text').text()).toBe(savedMessage.text.trim())
  finishEdit(Response.json(editedMessage))
  await flushPromises()
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('[data-message-id="12"] .message-text').text()).toBe(editedMessage.text.trim())
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.get('[data-message-id="12"] .message-timestamp time').attributes('datetime')).toBe(savedMessage.created_at)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test.each([
  { original: '', caption: 'Новая подпись' },
  { original: 'Старая подпись', caption: 'Новая подпись' },
  { original: 'Старая подпись', caption: '' },
])('edits an image caption from "$original" to "$caption"', async ({ original, caption }) => {
  const imageMessage = { ...savedMessage, text: original, file: messageImageFile }
  const edited = { ...editedMessage, text: caption, file: messageImageFile }
  const fetchMock = stubFetch([imageMessage]).mockResolvedValueOnce(Response.json(edited))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue('Черновик')
  const message = wrapper.get('[data-message-id="12"]')
  const image = message.get('.message-image').element
  await message.get('.message-edit-button').trigger('click')
  expect(wrapper.get('dialog label').text()).toBe('Подпись (необязательно)')
  expect(wrapper.get<HTMLTextAreaElement>('dialog textarea').element.value).toBe(original)
  await wrapper.get('dialog textarea').setValue(caption)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('PATCH')
  expect(new URL(request.url).pathname).toBe('/api/conversations/8/messages/12')
  expect(await request.json()).toEqual({ text: caption })
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.get('[data-message-id="12"] .message-image').element).toBe(image)
  expect(wrapper.get('.message-image img').attributes('src')).toBe('/api/conversations/8/messages/12/files/21')
  expect(wrapper.find('.message-text').exists()).toBe(caption !== '')
  if (caption !== '') {
    expect(wrapper.get('.message-text').text()).toBe(caption)
  }
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.get('[data-message-id="12"] .message-timestamp time').attributes('datetime')).toBe(savedMessage.created_at)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test.each([400, 413, 403, 404, 503])('retains the edit draft and allows retrying after HTTP %s', async (status) => {
  const fetchMock = stubFetch([savedMessage])
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(Response.json(editedMessage))
  const wrapper = await openHistory()
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('dialog [role="alert"]').text()).not.toBe('')
  expect(wrapper.get<HTMLTextAreaElement>('dialog textarea').element.value).toBe(editedMessage.text)
  expect(wrapper.get('.message-text').text()).toBe(savedMessage.text.trim())
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
})

test('reports an expired session when editing a message', async () => {
  stubFetch([savedMessage]).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openHistory()
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('aborts editing when the history is hidden and ignores the late response', async () => {
  let finishEdit!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage]).mockReturnValueOnce(new Promise((resolve) => { finishEdit = resolve }))
  const wrapper = await openHistory()
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await wrapper.setProps({ isVisible: false })
  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  finishEdit(Response.json(editedMessage))
  await flushPromises()
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.get('.message-text').text()).toBe(savedMessage.text.trim())
})

test('closes editing for a remotely deleted message and ignores the late edit', async () => {
  const streams = stubEventSource()
  let finishEdit!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage])
    .mockReturnValueOnce(new Promise((resolve) => { finishEdit = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  streams[0].dispatchEvent(new Event('messages_deleted'))
  await flushPromises()
  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  expect(wrapper.find('dialog').exists()).toBe(false)
  finishEdit(Response.json(editedMessage))
  await flushPromises()
  expect(wrapper.find('.message').exists()).toBe(false)
})

test('preserves a confirmed edit when an older history response arrives', async () => {
  const streams = stubEventSource()
  const sent = { ...savedMessage, id: 13, text: 'Новое сообщение' }
  let finishHistory!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage])
    .mockImplementationOnce(async (request) => Response.json({
      ...sent, client_message_id: (await request.json()).client_message_id,
    }, { status: 201 }))
    .mockReturnValueOnce(new Promise((resolve) => { finishHistory = resolve }))
    .mockResolvedValueOnce(Response.json({ ...editedMessage, id: sent.id }))
    .mockResolvedValueOnce(Response.json({ messages: [savedMessage, { ...editedMessage, id: sent.id }], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(sent.text)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  streams[0].dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  await wrapper.get('[data-edit-message-id="13"]').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  finishHistory(Response.json({ messages: [sent], next_cursor: null }))
  await flushPromises()
  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET', 'PATCH', 'GET'])
  expect(wrapper.get('[data-message-id="13"] .message-text').text()).toBe(editedMessage.text.trim())
  expect(wrapper.findAll('.message')).toHaveLength(2)
})

test.each(['direct', 'group'] as const)('updates an incoming message on an editing signal in %s history', async (type) => {
  const streams = stubEventSource()
  const incoming = { ...savedMessage, sender_user_id: 2 }
  const edited = { ...incoming, text: editedMessage.text, edited_at: editedMessage.edited_at }
  const unrelated = { ...savedMessage, id: 13 }
  const fetchMock = stubFetch([incoming], incoming.id)
    .mockResolvedValueOnce(Response.json({ messages: [edited, unrelated], next_cursor: null }))
  const wrapper = await openHistory(true, type)
  await wrapper.get('textarea').setValue('Черновик')
  streams[0].dispatchEvent(new Event('messages_edited'))
  await flushPromises()
  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual(['', '?after_id=11'])
  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('.message-text').text()).toBe(edited.text.trim())
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.get(`[data-message-id="${incoming.id}"] .message-timestamp time`).attributes('datetime')).toBe(incoming.created_at)
  expect(wrapper.find('.load-older-messages').exists()).toBe(true)
  expect(wrapper.get('textarea').element.value).toBe('Черновик')
})

test('preserves the visible scroll anchor when an earlier message grows after editing', async () => {
  const streams = stubEventSource()
  const later = { ...savedMessage, id: 13, text: 'Следующее сообщение' }
  stubFetch([later, savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [editedMessage, later], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body').element
  Object.defineProperty(history, 'scrollHeight', { value: 800 })
  Object.defineProperty(history, 'clientHeight', { value: 200 })
  history.scrollTop = 300
  await wrapper.get('.history-body').trigger('scroll')
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.dataset.messageId === '12') {
      return new DOMRect(0, -200, 100, 100)
    }
    if (this.dataset.messageId === '13') {
      const offset = wrapper.find('.message-edited-indicator').exists() ? 60 : 0
      return new DOMRect(0, 320 + offset - history.scrollTop, 100, 100)
    }
    return new DOMRect(0, 0, 100, 200)
  })
  streams[0].dispatchEvent(new Event('messages_edited'))
  await flushPromises()
  expect(history.scrollTop).toBe(360)
})

test('rechecks when editing signals arrive during reconciliation', async () => {
  const streams = stubEventSource()
  const latest = { ...editedMessage, text: 'Следующая редакция', edited_at: '2026-12-15T10:06:00Z' }
  let finishReconciliation!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage])
    .mockReturnValueOnce(new Promise((resolve) => { finishReconciliation = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = await openHistory()
  streams[0].dispatchEvent(new Event('messages_edited'))
  streams[0].dispatchEvent(new Event('messages_edited'))
  expect(fetchMock).toHaveBeenCalledTimes(2)
  finishReconciliation(Response.json({ messages: [editedMessage], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(wrapper.get('.message-text').text()).toBe(latest.text)
})

test('does not replace a confirmed local edit with an earlier reconciliation response', async () => {
  const streams = stubEventSource()
  let finishReconciliation!: (response: Response) => void
  const fetchMock = stubFetch([savedMessage])
    .mockReturnValueOnce(new Promise((resolve) => { finishReconciliation = resolve }))
    .mockResolvedValueOnce(Response.json(editedMessage))
    .mockResolvedValueOnce(Response.json({ messages: [editedMessage], next_cursor: null }))
  const wrapper = await openHistory()
  streams[0].dispatchEvent(new Event('messages_edited'))
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
  finishReconciliation(Response.json({ messages: [savedMessage], next_cursor: null }))
  await flushPromises()
  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'GET', 'PATCH', 'GET'])
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
})

test('does not replace a newer reconciled edit with an earlier PATCH response', async () => {
  const streams = stubEventSource()
  let finishEdit!: (response: Response) => void
  const latest = { ...editedMessage, text: 'Следующая редакция', edited_at: '2026-12-15T10:06:00Z' }
  const fetchMock = stubFetch([savedMessage])
    .mockReturnValueOnce(new Promise((resolve) => { finishEdit = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = await openHistory()
  await wrapper.get('.message-edit-button').trigger('click')
  await wrapper.get('dialog textarea').setValue(editedMessage.text)
  await wrapper.get('dialog form').trigger('submit')
  streams[0].dispatchEvent(new Event('messages_edited'))
  await flushPromises()
  expect(wrapper.get('.message-text').text()).toBe(latest.text)
  expect(wrapper.get<HTMLTextAreaElement>('dialog textarea').element.value).toBe(editedMessage.text)
  finishEdit(Response.json(editedMessage))
  await flushPromises()
  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'PATCH', 'GET', 'GET'])
  expect(wrapper.find('dialog').exists()).toBe(false)
  expect(wrapper.get('.message-text').text()).toBe(latest.text)
})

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

test('omits the author label in saved messages', async () => {
  stubFetch([{ ...savedMessage, sender_username: currentUser.username }])
  const wrapper = await openHistory(true, 'personal')

  expect(wrapper.get('.message-text').text()).toBe(draft.trim())
  expect(wrapper.find('.message-author').exists()).toBe(false)
})

test('shows author usernames for group messages when identity is available', async () => {
  const incoming = { ...savedMessage, id: 11, sender_user_id: 2, sender_username: 'boris', text: 'Входящее' }
  const system = { ...incoming, id: 10, kind: 'joined_by_link', text: 'Участник вступил в группу' } satisfies ConversationMessage
  const legacy = { ...savedMessage, id: 9, sender_user_id: 2, text: 'Сообщение без имени автора' }
  stubFetch([savedMessage, incoming, system, legacy])
  const wrapper = await openHistory(true, 'group')

  const [unlabeled, notice, received, sent] = wrapper.findAll('.message')
  expect(unlabeled.find('.message-author').exists()).toBe(false)
  expect(notice.find('.message-author').exists()).toBe(false)
  expect(received.get('.message-author').text()).toBe('boris')
  expect(sent.get('.message-author').text()).toBe(currentUser.username)
})

test.each(['direct', 'group'] as const)('shows each consecutive author once and marks the series in %s history', async (type) => {
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([
    { ...incoming, id: 17 },
    { ...incoming, id: 16, kind: 'joined_by_link' },
    { ...incoming, id: 15 },
    { ...savedMessage, id: 14 },
    { ...incoming, id: 13 },
    { ...incoming, id: 12, sender_username: undefined },
    { ...incoming, id: 11 },
  ])
  const wrapper = await openHistory(true, type)

  const messages = wrapper.findAll('.message')
  const authors = messages.map((message) =>
    message.element.querySelector('.message-author')?.textContent?.trim(),
  )
  expect(authors).toEqual([
    'boris', undefined, undefined, currentUser.username, 'boris', undefined, 'boris',
  ])
  expect(messages.map((message) => message.classes('message-continuation'))).toEqual([
    false, true, true, false, false, false, false,
  ])
  expect(messages.map((message) => message.classes('message-continues'))).toEqual([
    true, true, false, false, false, false, false,
  ])
})

test('shows local dates and starts a new author series at midnight', async () => {
  const beforeMidnight = { ...savedMessage, created_at: new Date(2026, 11, 15, 23, 59).toISOString() }
  const afterMidnight = { ...savedMessage, id: 13, created_at: new Date(2026, 11, 16, 0, 1).toISOString() }
  stubFetch([afterMidnight, beforeMidnight])
  const wrapper = await openHistory()

  const rows = wrapper.findAll('.message-list > li')
  expect(rows).toHaveLength(4)
  expect(rows[0].get('time').attributes('datetime')).toBe('2026-12-15')
  expect(rows[0].text()).toContain('15 декабря')
  expect(rows[1].get('.message-author').text()).toBe(currentUser.username)
  expect(rows[1].classes()).not.toContain('message-continues')
  expect(rows[2].get('time').attributes('datetime')).toBe('2026-12-16')
  expect(rows[2].text()).toContain('16 декабря')
  expect(rows[3].get('.message-author').text()).toBe(currentUser.username)
  expect(rows[3].classes()).not.toContain('message-continuation')
})

test('groups dates and author runs across the boundary when older messages are loaded', async () => {
  const currentDay = new Date(2026, 11, 16, 10).toISOString()
  const previousDay = new Date(2026, 11, 15, 10).toISOString()
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([{ ...incoming, id: 12, created_at: currentDay }], 12).mockResolvedValueOnce(Response.json({
    messages: [{ ...incoming, id: 11, created_at: currentDay }, { ...incoming, id: 10, created_at: previousDay }],
    next_cursor: null,
  }))
  const wrapper = await openHistory()
  expect(wrapper.get('.message-author').text()).toBe('boris')

  await wrapper.get('.history-body button').trigger('click')
  await flushPromises()

  expect(wrapper.findAll('.message-day time').map((day) => day.attributes('datetime'))).toEqual([
    '2026-12-15', '2026-12-16',
  ])
  const [, older, newer] = wrapper.findAll('.message')
  expect(older.get('.message-author').text()).toBe('boris')
  expect(newer.find('.message-author').exists()).toBe(false)
  expect(older.classes()).not.toContain('message-continuation')
  expect(older.classes()).toContain('message-continues')
  expect(newer.classes()).toContain('message-continuation')
  expect(newer.classes()).not.toContain('message-continues')
})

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

test('loads the first unread message outside the latest page and catches up without counting existing unread messages', async () => {
  const firstUnread = { ...savedMessage, id: 12, sender_user_id: 2, text: 'Первое непрочитанное' }
  const latest = { ...firstUnread, id: 80, text: 'Последнее сообщение' }
  const fetchMock = stubFetch([latest], latest.id)
    .mockResolvedValueOnce(Response.json({ messages: [firstUnread], next_cursor: firstUnread.id }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true, firstUnreadMessageId: firstUnread.id },
  })
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=11', '?after_id=12',
  ])
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    firstUnread.text, latest.text,
  ])
  expect(wrapper.get('.history-body button').text()).toBe('Загрузить более ранние сообщения')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  expect(wrapper.get('.unread-messages-divider').element.nextElementSibling?.getAttribute('data-message-id')).toBe('12')
})

test('preserves the unread boundary while the open conversation is marked as read', async () => {
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([{ ...incoming, id: 13 }, incoming])
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true, firstUnreadMessageId: 13 },
  })
  await flushPromises()
  await wrapper.setProps({ firstUnreadMessageId: undefined })

  const divider = wrapper.get('.unread-messages-divider')
  expect(divider.text()).toBe('Непрочитанные сообщения')
  expect(divider.element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  expect(wrapper.findAll('.message-author').map((author) => author.text())).toEqual(['boris', 'boris'])

  await wrapper.setProps({ isVisible: false })
  await wrapper.setProps({ isVisible: true })
  expect(wrapper.find('.unread-messages-divider').exists()).toBe(false)
})

test('marks and counts distinct incoming messages while reading older history', async () => {
  const [incoming, another, latest] = [13, 16, 17].map((id) => ({
    ...savedMessage,
    id,
    sender_user_id: 2,
  }))
  const system = { ...incoming, id: 14, kind: 'joined_by_link' }
  const outgoing = { ...savedMessage, id: 15 }
  const streams = stubEventSource()
  stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [incoming, system, outgoing], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [incoming, another], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = await openHistory()
  const [stream] = streams
  const history = wrapper.get('.history-body')
  Object.defineProperties(history.element, {
    scrollHeight: { value: 800 },
    clientHeight: { value: 200 },
  })
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)

  history.element.scrollTop = 100
  await history.trigger('scroll')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('1')
  const divider = () => wrapper.get('.new-messages-divider')
  expect(divider().text()).toBe('Новые сообщения')
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('2')
  expect(wrapper.findAll('.new-messages-divider')).toHaveLength(1)
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  expect(history.element.scrollTop).toBe(100)

  await wrapper.get('.jump-to-latest').trigger('click')
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)
  expect(wrapper.find('.new-messages-divider').exists()).toBe(false)
  history.element.scrollTop = 100
  await history.trigger('scroll')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('1')
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('17')

  history.element.scrollTop = 600
  await history.trigger('scroll')
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)
  expect(wrapper.find('.new-messages-divider').exists()).toBe(false)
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

test('submits the draft only on an unmodified Enter outside IME composition', async () => {
  const fetchMock = stubFetch().mockImplementationOnce(async (request) => Response.json({
    ...savedMessage, client_message_id: (await request.clone().json()).client_message_id,
  }, { status: 201 }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)

  for (const options of [{ isComposing: true }, { shiftKey: true }, { repeat: true }]) {
    await field.trigger('keydown', { key: 'Enter', ...options })
  }
  expect(fetchMock).toHaveBeenCalledOnce()

  await field.trigger('keydown', { key: 'Enter' })
  await flushPromises()

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ text: draft, client_message_id: expect.stringMatching(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/) })
  expect(field.element.value).toBe('')
})

test.each([
  { text: '', expectedText: '' },
  { text: '  Фото\nс прогулки  ', expectedText: '  Фото\r\nс прогулки  ' },
])('sends an image with caption $text and clears the composer after confirmation', async ({ text, expectedText }) => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const fileMetadata = { ...messageImageFile, filename: file.name, size: file.size }
  let confirmSend!: (result: Awaited<ReturnType<typeof conversationApi.sendConversationMessage>>) => void
  stubFetch()
  const sendMock = vi.spyOn(conversationApi, 'sendConversationMessage')
    .mockReturnValueOnce(new Promise((resolve) => { confirmSend = resolve }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  const send = wrapper.get('form button[type="submit"]')

  expect(send.attributes('disabled')).toBeDefined()
  await selectMessageFile(wrapper, file)
  expect(field.attributes('required')).toBeUndefined()
  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(send.attributes('disabled')).toBeUndefined()
  await field.setValue(text)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(sendMock).toHaveBeenCalledOnce()
  const [conversationId, sentText, clientMessageId, , sentFile] = sendMock.mock.calls[0]
  expect(conversationId).toBe(8)
  expect(sentText).toBe(text)
  expect(clientMessageId).toEqual(expect.stringMatching(/^[0-9a-f-]{36}$/))
  expect(sentFile).toBe(file)
  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(wrapper.get('.message-file-picker input').attributes('disabled')).toBeDefined()
  expect(wrapper.get('[aria-label="Убрать изображение"]').attributes('disabled')).toBeDefined()
  expect(field.attributes('disabled')).toBeDefined()

  confirmSend({ status: 'sent', message: { ...savedMessage, text: expectedText, client_message_id: clientMessageId, file: fileMetadata } })
  await flushPromises()

  expect(field.element.value).toBe('')
  expect(field.attributes('required')).toBeDefined()
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.get('[data-message-id="12"] .message-image img').attributes('src')).toBe('/api/conversations/8/messages/12/files/21')
  expect(wrapper.find('.message-text').exists()).toBe(text !== '')
  expect(send.attributes('disabled')).toBeDefined()
})

test.each([
  { status: 'invalid-file', error: 'Проверьте изображение JPEG или PNG и подпись.' },
  { status: 'too-large', error: 'Превышен допустимый размер файла или сообщения.' },
] as const)('preserves the selected image and caption after $status', async ({ status, error }) => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  stubFetch()
  vi.spyOn(conversationApi, 'sendConversationMessage').mockResolvedValueOnce({ status })
  const wrapper = await openHistory()
  await selectMessageFile(wrapper, file)
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe(error)
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(wrapper.get('.message-file-picker input').attributes('disabled')).toBeUndefined()
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeUndefined()
})

test.each([
  { change: 'none', reuseId: true },
  { change: 'caption', reuseId: false },
  { change: 'file', reuseId: false },
])('retries an unconfirmed image send with $change changed', async ({ change, reuseId }) => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const replacement = new File(['other image'], 'other.png', { type: 'image/png' })
  stubFetch()
  const sendMock = vi.spyOn(conversationApi, 'sendConversationMessage')
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (_conversationId, text, clientMessageId, _signal, selectedFile) => {
      if (!selectedFile) throw new Error('Expected image')
      return {
        status: 'sent',
        message: { ...savedMessage, text, client_message_id: clientMessageId, file: { ...messageImageFile, filename: selectedFile.name, size: selectedFile.size } },
      }
    })
  const wrapper = await openHistory()
  await selectMessageFile(wrapper, file)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const first = sendMock.mock.calls[0]
  expect(first[4]).toBe(file)

  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  if (change === 'caption') await wrapper.get('textarea').setValue('Новая подпись')
  if (change === 'file') await selectMessageFile(wrapper, replacement)

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(sendMock).toHaveBeenCalledTimes(2)
  const retry = sendMock.mock.calls[1]
  expect(retry[2] === first[2]).toBe(reuseId)
  expect(retry[1]).toBe(change === 'caption' ? 'Новая подпись' : '')
  expect(retry[4]).toBe(change === 'file' ? replacement : file)
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.get('textarea').element.value).toBe('')
  expect(wrapper.find('.message-image').exists()).toBe(true)
})

test('removes a selected image without clearing the text draft', async () => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const fetchMock = stubFetch().mockImplementationOnce(async (request) => {
    const body = await request.clone().json()
    return Response.json({ ...savedMessage, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
  })
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await selectMessageFile(wrapper, file)
  await wrapper.get('[aria-label="Убрать изображение"]').trigger('click')

  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(wrapper.get('textarea').attributes('required')).toBeDefined()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const request = fetchMock.mock.calls[1][0]
  expect(request.headers.get('Content-Type')).toBe('application/json')
  expect((await request.json()).text).toBe(draft)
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
  const body = await request.json()
  expect(body).toEqual({ text: draft, client_message_id: expect.any(String) })
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.find('li').exists()).toBe(false)

  confirmSend(Response.json({ ...savedMessage, client_message_id: body.client_message_id }, { status: 201 }))
  await flushPromises()

  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe('')
})

test.each([
  { edit: undefined, reuse: true },
  { edit: 'Новый черновик', reuse: false },
])('uses the appropriate client message ID when retrying, reuse=$reuse', async ({ edit, reuse }) => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const first = await fetchMock.mock.calls[1][0].json()
  if (edit !== undefined) await field.setValue(edit)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const retry = await fetchMock.mock.calls[2][0].json()
  expect(retry.text).toBe(edit ?? draft)
  expect(retry.client_message_id === first.client_message_id).toBe(reuse)
  expect(field.element.value).toBe('')
})

test('preserves the draft and starts a new send attempt only when requested after HTTP 410', async () => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ error: 'message deleted' }, { status: 410 }))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const first = await fetchMock.mock.calls[1][0].json()

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const retry = await fetchMock.mock.calls[2][0].json()
  expect(retry).toEqual(first)
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение уже было отправлено и удалено. Повторная отправка создаст новое сообщение.')
  expect(field.element.value).toBe(draft)
  expect(wrapper.find('.message-text').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('Обновить историю')

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const next = await fetchMock.mock.calls[3][0].json()
  expect(next.text).toBe(draft)
  expect(next.client_message_id).not.toBe(first.client_message_id)
  expect(field.element.value).toBe('')
  expect(wrapper.get('.message-text').text()).toBe(draft.trim())
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test.each([
  { edit: undefined, expected: '' },
  { edit: 'Новый черновик', expected: 'Новый черновик' },
])('recovers the sent message and leaves $expected in the composer', async ({ edit, expected }) => {
  let clientMessageId: string | undefined
  const fetchMock = stubFetch()
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({
      messages: [{ ...savedMessage, client_message_id: clientMessageId }], next_cursor: null,
    }))
    .mockImplementationOnce(async () => Response.json({
      messages: [{ ...savedMessage, client_message_id: clientMessageId }], next_cursor: null,
    }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(fetchMock).toHaveBeenCalledTimes(2)

  if (edit !== undefined) {
    await wrapper.get('textarea').setValue(edit)
  }
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET', 'GET'])
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe(expected)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

function stubUnconfirmedEditedSend(text = editedMessage.text) {
  let clientMessageId: string
  const stored = () => ({ ...editedMessage, text, client_message_id: clientMessageId })
  const fetchMock = stubFetch()
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.clone().json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
  return { fetchMock, stored }
}

test.each([
  { text: editedMessage.text, newDraft: undefined, expected: '' },
  { text: editedMessage.text, newDraft: 'Новый черновик', expected: 'Новый черновик' },
  { text: draft, newDraft: undefined, expected: '' },
])('verifies an edited send with its original text and UUID, preserving draft $expected', async ({ text, newDraft, expected }) => {
  const { fetchMock, stored } = stubUnconfirmedEditedSend(text)
  let finishVerification!: (response: Response) => void
  fetchMock.mockReturnValueOnce(new Promise((resolve) => { finishVerification = resolve }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  if (newDraft !== undefined) await field.setValue(newDraft)
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET', 'GET', 'POST'])
  const original = await fetchMock.mock.calls[1][0].json()
  expect(await fetchMock.mock.calls[4][0].json()).toEqual(original)
  expect(original.text).toBe(draft)
  expect(field.element.value).toBe(newDraft ?? draft)
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('.message-text').text()).toBe(text.trim())

  const current = { ...stored(), text: 'Следующая редакция', edited_at: '2026-12-15T10:06:00Z' }
  finishVerification(Response.json(current, { status: 201 }))
  await flushPromises()
  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('.message-text').text()).toBe(current.text)
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(field.element.value).toBe(expected)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('retains the original attempt after a failed verification of an edited message', async () => {
  const { fetchMock, stored } = stubUnconfirmedEditedSend()
  fetchMock.mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json(stored(), { status: 201 }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('textarea').element.value).toBe(draft)

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  const requests = fetchMock.mock.calls.map(([request]) => request).filter((request) => request.method === 'POST')
  const bodies = await Promise.all(requests.map((request) => request.json()))
  expect(bodies).toHaveLength(3)
  expect(bodies[1]).toEqual(bodies[0])
  expect(bodies[2]).toEqual(bodies[0])
  expect(wrapper.get('textarea').element.value).toBe('')
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

function stubUnconfirmedImageSend(file: File, text: string, editedAt?: string) {
  let clientMessageId: string
  const stored = (): ConversationMessage => ({
    ...savedMessage,
    text: editedAt === undefined ? text.replace(/\r\n|\r|\n/g, '\r\n') : text,
    client_message_id: clientMessageId,
    edited_at: editedAt,
    file: { ...messageImageFile, filename: file.name, size: file.size },
  })
  const fetchMock = stubFetch()
  const sendMock = vi.spyOn(conversationApi, 'sendConversationMessage')
    .mockImplementationOnce(async (_conversationId, _text, id) => {
      clientMessageId = id
      throw new TypeError('Network request failed')
    })
  return { fetchMock, sendMock, stored }
}

test.each([
  { caption: '', editedCaption: undefined, change: 'none' },
  { caption: draft, editedCaption: '', change: 'caption' },
  { caption: draft, editedCaption: undefined, change: 'file' },
  { caption: draft, editedCaption: undefined, change: 'remove' },
] as const)('verifies the original image send after $change change to the draft', async ({ caption, editedCaption, change }) => {
  const file = new File(['first'], 'photo.png', { type: 'image/png' })
  const replacement = new File(['other'], file.name, { type: 'image/png' })
  const { fetchMock, sendMock, stored } = stubUnconfirmedImageSend(
    file, editedCaption ?? caption, editedCaption === undefined ? undefined : editedMessage.edited_at,
  )
  let finishVerification!: (result: Awaited<ReturnType<typeof conversationApi.sendConversationMessage>>) => void
  fetchMock.mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
  sendMock.mockReturnValueOnce(new Promise((resolve) => { finishVerification = resolve }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await selectMessageFile(wrapper, file)
  await field.setValue(caption)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  if (change === 'caption') await field.setValue('Новая подпись')
  if (change === 'file') await selectMessageFile(wrapper, replacement)
  if (change === 'remove') await wrapper.get('[aria-label="Убрать изображение"]').trigger('click')
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'GET', 'GET'])
  expect(sendMock).toHaveBeenCalledTimes(2)
  const original = sendMock.mock.calls[0]
  const verification = sendMock.mock.calls[1]
  expect(verification).toEqual(original)
  expect(verification[4]).toBe(file)
  expect(original[1]).toBe(caption)
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeDefined()

  finishVerification({ status: 'sent', message: stored() })
  await flushPromises()

  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('.message-image img').attributes('src')).toBe('/api/conversations/8/messages/12/files/21')
  expect(wrapper.find('.message-edited-indicator').exists()).toBe(editedCaption !== undefined)
  expect(field.element.value).toBe(change === 'none' ? '' : change === 'caption' ? 'Новая подпись' : caption)
  expect(wrapper.find('.message-file-selection').exists()).toBe(change === 'file' || change === 'caption')
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)

  if (change === 'file') {
    sendMock.mockImplementationOnce(async (_conversationId, _text, clientMessageId) => {
      return { status: 'sent', message: { ...stored(), id: 13, client_message_id: clientMessageId, file: { ...stored().file!, id: 22 } } }
    })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(sendMock).toHaveBeenCalledTimes(3)
    const next = sendMock.mock.calls[2]
    expect(next[2]).not.toBe(original[2])
    expect(next[4]).toBe(replacement)
  }
})

test('recovers file metadata from the confirmed response when history has only the message text', async () => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const { fetchMock, sendMock, stored } = stubUnconfirmedImageSend(file, draft)
  fetchMock.mockImplementationOnce(async () => Response.json({ messages: [{ ...stored(), file: undefined }], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [{ ...stored(), file: undefined }], next_cursor: null }))
  sendMock.mockImplementationOnce(async () => ({ status: 'sent', message: stored() }))
  const wrapper = await openHistory()
  await selectMessageFile(wrapper, file)
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(sendMock).toHaveBeenCalledTimes(2)
  expect(sendMock.mock.calls[1][4]).toBe(file)
  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('.message-image img').attributes('src')).toBe('/api/conversations/8/messages/12/files/21')
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.get('textarea').element.value).toBe('')
})

test('retains the original image attempt after a failed verification', async () => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const { fetchMock, sendMock, stored } = stubUnconfirmedImageSend(file, '')
  fetchMock.mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
  sendMock.mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async () => ({ status: 'sent', message: stored() }))
  const wrapper = await openHistory()
  await selectMessageFile(wrapper, file)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('.message-file-name').text()).toBe(file.name)

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(sendMock).toHaveBeenCalledTimes(3)
  expect(sendMock.mock.calls[1]).toEqual(sendMock.mock.calls[0])
  expect(sendMock.mock.calls[2]).toEqual(sendMock.mock.calls[0])
  expect(sendMock.mock.calls.every((args) => args[4] === file)).toBe(true)
  expect(wrapper.findAll('.message-image')).toHaveLength(1)
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test.each([409, 410])('keeps the image draft when server verification returns HTTP %s', async (status) => {
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  const { fetchMock, sendMock, stored } = stubUnconfirmedImageSend(file, draft)
  fetchMock.mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
  sendMock.mockResolvedValueOnce({ status: status === 409 ? 'conflict' : 'deleted' })
  const wrapper = await openHistory()
  await selectMessageFile(wrapper, file)
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(sendMock).toHaveBeenCalledTimes(2)
  expect(sendMock.mock.calls[1]).toEqual(sendMock.mock.calls[0])
  expect(sendMock.mock.calls[1][4]).toBe(file)
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(wrapper.find('.message-image').exists()).toBe(status === 409)
  expect(wrapper.get('[role="alert"]').text()).toContain(status === 409 ? 'Идентификатор отправки' : 'удалено')
})

test.each([
  { status: 409, error: 'Идентификатор отправки уже использован для другого сообщения.' },
  { status: 410, error: 'Сообщение уже было отправлено и удалено.' },
])('keeps the draft when the server rejects verification of an edited message with HTTP $status', async ({ status, error }) => {
  const { fetchMock } = stubUnconfirmedEditedSend()
  fetchMock.mockResolvedValueOnce(new Response(null, { status }))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, id: 13, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain(error)
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(fetchMock).toHaveBeenCalledTimes(5)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(status === 409)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const original = await fetchMock.mock.calls[1][0].json()
  const next = await fetchMock.mock.calls[5][0].json()
  expect(next.text).toBe(draft)
  expect(next.client_message_id).not.toBe(original.client_message_id)
  expect(wrapper.get('textarea').element.value).toBe('')
})

test('accepts an edited message returned by a manual retry of the original send', async () => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (request) => Response.json({
      ...editedMessage, client_message_id: (await request.clone().json()).client_message_id,
    }, { status: 201 }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(await fetchMock.mock.calls[2][0].json()).toEqual(await fetchMock.mock.calls[1][0].json())
  expect(wrapper.get('textarea').element.value).toBe('')
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
})

test.each([
  { scenario: 'legacy message without client ID', message: { ...savedMessage }, matchingClientID: false },
  { scenario: 'outgoing message with another client ID', message: { ...savedMessage, client_message_id: '98b70985-cc56-4df5-b39f-b951a9976712' }, matchingClientID: false },
  { scenario: 'incoming message with the same client ID', message: incomingForReading, matchingClientID: true },
  { scenario: 'outgoing message with the same client ID and different text', message: { ...savedMessage, text: 'Другой текст' }, matchingClientID: true },
  { scenario: 'message from another conversation with the same client ID', message: { ...savedMessage, conversation_id: 9 }, matchingClientID: true },
])('keeps the draft when history contains $scenario', async ({ message, matchingClientID }) => {
  let clientMessageId: string | undefined
  stubFetch([savedMessage])
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({
      messages: [{
        ...message, id: savedMessage.id + 1,
        ...(matchingClientID ? { client_message_id: clientMessageId } : {}),
      }],
      next_cursor: null,
    }))
    .mockImplementationOnce(async () => Response.json({
      messages: [savedMessage, ...(message.conversation_id === historyProps.conversationId ? [{
        ...message, id: savedMessage.id + 1,
        ...(matchingClientID ? { client_message_id: clientMessageId } : {}),
      }] : [])],
      next_cursor: null,
    }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
})

test.each([
  { status: 400, message: 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.' },
  { status: 404, message: 'Переписка недоступна.' },
  { status: 409, message: 'Идентификатор отправки уже использован для другого сообщения. Повторите отправку.' },
  { status: 410, message: 'Сообщение уже было отправлено и удалено. Повторная отправка создаст новое сообщение.' },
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
  stubVisibleMessages()
  const markRead = vi.fn(savedReadMarker)
  const fetchMock = stubFetch([{ ...incomingForReading, text: 'Четвёртое' }], 12, markRead)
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
    await wrapper.get('.history-body button[type="button"]').trigger('click')
    await flushPromises()
  }

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=10',
  ])
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    'Первое',
    'Второе',
    'Третье',
    'Четвёртое',
  ])
  expect(wrapper.find('.load-older-messages').exists()).toBe(false)
  expect(markRead).toHaveBeenCalledTimes(1)
})

test('keeps visible messages and retries the same cursor after an older page fails', async () => {
  const fetchMock = stubFetch([savedMessage], savedMessage.id)
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  const wrapper = await openHistory()

  await wrapper.get('.history-body button[type="button"]').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить более ранние сообщения.')
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())

  await wrapper.get('.history-body button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=12',
  ])
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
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
