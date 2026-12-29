// @vitest-environment node

import { afterEach, expect, test, vi } from 'vitest'
import type { ConversationMessage } from './messagesApi'

// Use native Request and FormData to verify the transmitted filename and bytes.
vi.stubGlobal('window', { location: new URL('http://localhost:3000') })
const { sendConversationMessage } = await import('./messagesApi')

afterEach(() => vi.unstubAllGlobals())

const clientMessageId = '0c9346c6-bc87-4a2d-b813-22c4110d3a14'
const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47])
const image = new File([bytes], 'Фото.png', { type: 'image/png' })
const jpeg = new File([new Uint8Array([0xff, 0xd8, 0xff, 0xd9])], 'photo.jpg', { type: 'image/jpeg' })
const pdf = new File(['%PDF-1.4\n%%EOF\n'], 'Отчёт.pdf', { type: 'application/pdf' })
const docxMimeType = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'
const docx = new File([new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0x14, 0x00])], 'Договор.docx', { type: docxMimeType })
const message: ConversationMessage = {
  id: 50,
  conversation_id: 7,
  sender_user_id: 8,
  kind: 'sent',
  client_message_id: clientMessageId,
  text: 'Фото',
  created_at: '2026-12-23T12:00:00Z',
  file: {
    id: 11,
    filename: image.name,
    size: image.size,
    mime_type: 'image/png',
    metadata: { image_width: 32, image_height: 16 },
  },
}
const pdfMessage: ConversationMessage = {
  ...message,
  text: 'Документ',
  file: { id: 12, filename: pdf.name, size: pdf.size, mime_type: 'application/pdf', metadata: {} },
}
const docxMessage: ConversationMessage = {
  ...pdfMessage,
  file: { id: 13, filename: docx.name, size: docx.size, mime_type: docxMimeType, metadata: {} },
}

test.each([
  { file: image, text: '  Фото 👋\n', expectedText: '  Фото 👋\r\n', mimeType: 'image/png' },
  { file: jpeg, text: '', expectedText: '', mimeType: 'image/jpeg' },
  { file: pdf, text: '  Документ\n', expectedText: '  Документ\r\n', mimeType: 'application/pdf' },
  { file: new File([pdf], 'report.PDF'), text: '', expectedText: '', mimeType: 'application/pdf' },
  { file: docx, text: '  Договор\n', expectedText: '  Договор\r\n', mimeType: docxMimeType },
  { file: new File([docx], 'report.DOCX'), text: '', expectedText: '', mimeType: docxMimeType },
])('sends $file.name with caption $text', async ({ file, text, expectedText, mimeType }) => {
  const saved = {
    ...message,
    text: expectedText,
    file: { ...message.file!, filename: file.name, size: file.size, mime_type: mimeType,
      metadata: mimeType.startsWith('image/') ? message.file!.metadata : {} },
  }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(saved, { status: 201 }))
  vi.stubGlobal('fetch', fetchMock)

  await expect(sendConversationMessage(7, text, clientMessageId, new AbortController().signal, file))
    .resolves.toEqual({ status: 'sent', message: saved })

  const request = fetchMock.mock.calls[0][0]
  expect(request.method).toBe('POST')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/messages')
  expect(request.headers.get('Content-Type')).toMatch(/^multipart\/form-data; boundary=/)

  const form = await request.formData()
  expect([...form.keys()].sort()).toEqual(['client_message_id', 'file', 'text'])
  expect(form.get('client_message_id')).toBe(clientMessageId)
  expect(form.get('text')).toBe(expectedText)
  const uploaded = form.get('file')
  expect(uploaded).toBeInstanceOf(File)
  if (!(uploaded instanceof File)) {
    throw new Error('Expected file in multipart request')
  }
  expect(uploaded.name).toBe(file.name)
  expect(uploaded.type).toBe(file.type || 'application/octet-stream')
  expect(new Uint8Array(await uploaded.arrayBuffer())).toEqual(new Uint8Array(await file.arrayBuffer()))
})

test.each([
  { file: image, saved: message },
  { file: pdf, saved: pdfMessage },
  { file: docx, saved: docxMessage },
])('accepts the current caption when repeating the original $file.name send', async ({ file, saved }) => {
  const edited = { ...saved, text: '', edited_at: '2026-12-23T12:05:00Z' }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(edited, { status: 201 })))

  await expect(sendConversationMessage(7, saved.text, clientMessageId, new AbortController().signal, file))
    .resolves.toEqual({ status: 'sent', message: edited })
})

test.each([
  { status: 400, result: 'invalid-file' },
  { status: 401, result: 'session-expired' },
  { status: 404, result: 'unavailable' },
  { status: 409, result: 'conflict' },
  { status: 410, result: 'deleted' },
  { status: 413, result: 'too-large' },
  { status: 415, result: 'invalid-file' },
])('maps file send HTTP $status to $result', async ({ status, result }) => {
  for (const file of [image, pdf, docx]) {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ error: 'request failed' }, { status })))
    await expect(sendConversationMessage(7, message.text, clientMessageId, new AbortController().signal, file))
      .resolves.toEqual({ status: result })
  }
})

test.each([
  undefined,
  { ...message.file!, id: 0 },
  { ...message.file!, filename: 'other.png' },
  { ...message.file!, size: image.size + 1 },
  { ...message.file!, mime_type: 'text/plain' },
  { ...message.file!, mime_type: 'application/pdf' },
  { ...message.file!, metadata: undefined },
])('rejects unexpected file metadata %j', async (file) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ ...message, file }, { status: 201 })))

  await expect(sendConversationMessage(7, message.text, clientMessageId, new AbortController().signal, image))
    .rejects.toThrow('Unexpected message file response')
})

test.each([
  { file: pdf, saved: pdfMessage },
  { file: docx, saved: docxMessage },
])('rejects unexpected metadata for $file.name', async ({ file, saved }) => {
  for (const metadata of [
    { ...saved.file!, mime_type: 'image/png' },
    { ...saved.file!, metadata: null },
    { ...saved.file!, metadata: [] },
    { ...saved.file!, metadata: undefined },
  ]) {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json({ ...saved, file: metadata }, { status: 201 })))
    await expect(sendConversationMessage(7, saved.text, clientMessageId, new AbortController().signal, file))
      .rejects.toThrow('Unexpected message file response')
  }
})

test('rejects an unexpected file in a text message response', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json(message, { status: 201 })))

  await expect(sendConversationMessage(7, message.text, clientMessageId, new AbortController().signal))
    .rejects.toThrow('Unexpected file in text message response')
})

test('forwards cancellation to an image send request', async () => {
  const controller = new AbortController()
  const fetchMock = vi.fn((request: Request) => new Promise<Response>((_, reject) => {
    if (request.signal.aborted) {
      reject(request.signal.reason)
      return
    }
    request.signal.addEventListener('abort', () => reject(request.signal.reason), { once: true })
  }))
  vi.stubGlobal('fetch', fetchMock)

  const pending = sendConversationMessage(7, message.text, clientMessageId, controller.signal, image)
  const rejection = expect(pending).rejects.toMatchObject({ name: 'AbortError' })
  controller.abort()
  await rejection
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})
