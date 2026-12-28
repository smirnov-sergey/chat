import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import type { ConversationMessage } from './messagesApi'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, savedMessage, editedMessage, messageImageFile, stubFetch, openHistory } from './historyTestSupport'

setupHistoryTests()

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
