import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import { currentUser } from '../../test/currentUser'
import { setupHistoryTests, savedMessage, stubFetch, openHistory } from './historyTestSupport'
import * as conversationApi from './messagesApi'
import type { ConversationMessageFile } from './messagesApi'

setupHistoryTests()

const file: ConversationMessageFile = {
  id: 21, filename: 'Отчёт за месяц.pdf', size: 1536, mime_type: 'application/pdf', metadata: {},
}

const pdf = new File(['%PDF-1.4\n%%EOF\n'], file.filename, { type: 'application/pdf' })

async function selectPDF(wrapper: Awaited<ReturnType<typeof openHistory>>) {
  const input = wrapper.get<HTMLInputElement>('.message-file-picker input[type="file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: [pdf] })
  await input.trigger('change')
}

test.each(['direct', 'group', 'personal'] as const)('displays PDF files with and without captions in %s history', async (type) => {
  const captioned = {
    ...savedMessage, id: 13, sender_user_id: type === 'personal' ? currentUser.id : 2,
    text: 'Отчёт за месяц', file,
  }
  const documentOnly = { ...savedMessage, id: 14, text: '', file: { ...file, id: 22 } }
  stubFetch([documentOnly, captioned, savedMessage])
  const wrapper = await openHistory(true, type)

  expect(wrapper.get('[data-message-id="12"]').find('.message-document').exists()).toBe(false)
  const withCaption = wrapper.get('[data-message-id="13"]')
  expect(withCaption.get('.message-document-name').text()).toBe(file.filename)
  expect(withCaption.get('.message-document-details').text()).toBe('PDF · 1,5 КиБ')
  expect(withCaption.get('.message-document-download').attributes('href')).toBe('/api/conversations/8/messages/13/files/21')
  expect(withCaption.get('.message-document-download').attributes('download')).toBe(file.filename)
  expect(withCaption.get('.message-text').text()).toBe(captioned.text)
  expect(withCaption.find('img').exists()).toBe(false)

  const withoutCaption = wrapper.get('[data-message-id="14"]')
  expect(withoutCaption.get('.message-document-download').attributes('href')).toBe('/api/conversations/8/messages/14/files/22')
  expect(withoutCaption.find('.message-text').exists()).toBe(false)
  expect(withoutCaption.get('time').attributes('datetime')).toBe(documentOnly.created_at)
  expect(withoutCaption.find('.message-edit-button').exists()).toBe(true)
  expect(withoutCaption.find('.message-delete-button').exists()).toBe(true)
})

test('preserves the position of a PDF without a caption when older messages are loaded', async () => {
  const documentOnly = { ...savedMessage, text: '', file }
  const older = { ...savedMessage, id: 11, text: 'Ранее отправленное сообщение' }
  stubFetch([documentOnly], documentOnly.id)
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
  const wrapper = await openHistory()
  const history = wrapper.get('.history-body')
  Object.defineProperties(history.element, {
    scrollHeight: { value: 800 },
    clientHeight: { value: 200 },
  })
  const document = wrapper.get('.message-document')
  vi.spyOn(document.element, 'getBoundingClientRect').mockImplementation(() => new DOMRect(
    0, wrapper.find('[data-message-id="11"]').exists() ? 200 : 100, 256, 80,
  ))
  history.element.scrollTop = 100
  await history.trigger('scroll')

  await wrapper.get('.load-older-messages').trigger('click')
  await flushPromises()

  expect(history.element.scrollTop).toBe(200)
  expect(wrapper.findAll('[data-message-id]').map((item) => item.attributes('data-message-id'))).toEqual(['11', '12'])
  expect(wrapper.get('[data-message-id="12"] .message-document').element).toBe(document.element)
})

test.each(['', 'Отчёт за месяц'])('sends a selected PDF with caption %j', async (caption) => {
  let confirmSend!: (result: Awaited<ReturnType<typeof conversationApi.sendConversationMessage>>) => void
  stubFetch()
  const sendMock = vi.spyOn(conversationApi, 'sendConversationMessage')
    .mockReturnValueOnce(new Promise((resolve) => { confirmSend = resolve }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')

  await selectPDF(wrapper)
  expect(wrapper.get('.message-file-name').text()).toBe(pdf.name)
  expect(wrapper.find('.message-file-preview').exists()).toBe(false)
  expect(field.attributes('required')).toBeUndefined()
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeUndefined()
  await field.setValue(caption)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(sendMock).toHaveBeenCalledOnce()
  const [conversationId, text, clientMessageId, , sentFile] = sendMock.mock.calls[0]
  expect(conversationId).toBe(8)
  expect(text).toBe(caption)
  expect(sentFile).toBe(pdf)
  expect(wrapper.get('[aria-label="Убрать файл"]').attributes('disabled')).toBeDefined()

  confirmSend({ status: 'sent', message: { ...savedMessage, text: caption, client_message_id: clientMessageId,
    file: { ...file, size: pdf.size } } })
  await flushPromises()

  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(field.element.value).toBe('')
  expect(field.attributes('required')).toBeDefined()
  expect(wrapper.get('.message-document-download').attributes('download')).toBe(pdf.name)
})

test('retains the selected PDF and caption and retries with the original UUID', async () => {
  stubFetch()
  const sendMock = vi.spyOn(conversationApi, 'sendConversationMessage')
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (_conversationId, text, clientMessageId) => ({
      status: 'sent', message: { ...savedMessage, text, client_message_id: clientMessageId, file: { ...file, size: pdf.size } },
    }))
  const wrapper = await openHistory()
  await selectPDF(wrapper)
  await wrapper.get('textarea').setValue('Подпись')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('.message-file-name').text()).toBe(pdf.name)
  expect(wrapper.get('textarea').element.value).toBe('Подпись')

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(sendMock.mock.calls[1]).toEqual(sendMock.mock.calls[0])
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
  expect(wrapper.get('.message-document-name').text()).toBe(pdf.name)
})

test.each(['invalid-file', 'too-large'] as const)('retains a selected PDF after %s', async (status) => {
  stubFetch()
  vi.spyOn(conversationApi, 'sendConversationMessage').mockResolvedValueOnce({ status })
  const wrapper = await openHistory()
  await selectPDF(wrapper)
  await wrapper.get('textarea').setValue('Подпись')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  expect(wrapper.get('textarea').element.value).toBe('Подпись')
  expect(wrapper.get('.message-file-name').text()).toBe(pdf.name)
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeUndefined()
})
