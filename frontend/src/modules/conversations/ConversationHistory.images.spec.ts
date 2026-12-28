import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import * as conversationApi from './messagesApi'
import type { ConversationMessage } from './messagesApi'
import { currentUser } from '../../test/currentUser'
import { setupHistoryTests, draft, savedMessage, editedMessage, messageImageFile, stubFetch, openHistory } from './historyTestSupport'

setupHistoryTests()

async function selectMessageFile(wrapper: Awaited<ReturnType<typeof openHistory>>, file: File) {
  const input = wrapper.get<HTMLInputElement>('.message-file-picker input[type="file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change')
}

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
