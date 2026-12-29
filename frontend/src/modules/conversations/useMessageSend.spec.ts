// @vitest-environment node

import { expect, test, vi } from 'vitest'
import type { ConversationMessage, sendConversationMessage } from './messagesApi'
import { useMessageSend } from './useMessageSend'

vi.mock('./messagesApi', () => ({ sendConversationMessage: vi.fn() }))

type SendResult = Awaited<ReturnType<typeof sendConversationMessage>>

function savedMessage(clientMessageId: string, text: string): ConversationMessage {
  return {
    id: 12, conversation_id: 8, sender_user_id: 1, kind: 'sent',
    text, client_message_id: clientMessageId, created_at: '2026-12-15T10:00:00Z',
  }
}

function createSender() {
  const controller = new AbortController()
  const request = vi.fn<typeof sendConversationMessage>()
  const options = {
    conversationId: 8,
    currentUserId: 1,
    signal: controller.signal,
    canSend: vi.fn(() => true),
    refreshMessages: vi.fn<() => Promise<readonly ConversationMessage[] | undefined>>(),
    getRevision: vi.fn(() => 7),
    applySentMessage: vi.fn<(message: ConversationMessage, revision: number, recovered: boolean) => boolean | Promise<boolean>>(() => false),
    reconcileHistory: vi.fn(),
    removeDeletedMessage: vi.fn(async (_id: number) => {}),
    onSessionExpired: vi.fn(),
  }
  const sender = useMessageSend(options, request)
  return { sender, options, request, controller }
}

test('confirms an image with its original file and blocks duplicate sends while pending', async () => {
  const { sender, options, request } = createSender()
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  let resolve!: (result: SendResult) => void
  request.mockReturnValueOnce(new Promise((complete) => { resolve = complete }))
  sender.selectedFile.value = file
  sender.draft.value = 'Подпись'

  const pending = sender.send()
  await sender.send()
  expect(sender.isSending.value).toBe(true)
  expect(request).toHaveBeenCalledOnce()
  const [conversationId, text, clientMessageId, signal, sentFile] = request.mock.calls[0]
  expect(conversationId).toBe(8)
  expect(text).toBe('Подпись')
  expect(clientMessageId).toMatch(/^[a-f0-9-]{36}$/)
  expect(signal).toBe(options.signal)
  expect(sentFile).toBe(file)
  const message = savedMessage(clientMessageId, text)
  options.applySentMessage.mockReturnValueOnce(true)
  resolve({ status: 'sent', message })
  await pending

  expect(options.applySentMessage).toHaveBeenCalledWith(message, 7, false)
  expect(options.reconcileHistory).toHaveBeenCalledOnce()
  expect(sender.draft.value).toBe('')
  expect(sender.selectedFile.value).toBeNull()
  expect(sender.hasDraft.value).toBe(false)
  expect(sender.isSending.value).toBe(false)
  expect(sender.sendError.value).toBeNull()
})

test.each(['unchanged', 'caption', 'file'] as const)('uses the correct UUID after an unconfirmed send with %s draft', async (change) => {
  const { sender, request } = createSender()
  const file = new File(['image'], 'photo.png', { type: 'image/png' })
  sender.selectedFile.value = file
  sender.draft.value = 'Подпись'
  request.mockRejectedValueOnce(new TypeError('Network error'))
  await sender.send()
  expect(sender.sendError.value).toBe('unconfirmed')

  if (change === 'caption') {
    sender.draft.value = 'Новая подпись'
  } else if (change === 'file') {
    sender.selectedFile.value = new File(['other'], file.name, { type: file.type })
  }
  const retryFile = sender.selectedFile.value
  request.mockImplementationOnce(async (_id, text, uuid) => ({ status: 'sent', message: savedMessage(uuid, text) }))
  await sender.send()

  const [first, second] = request.mock.calls
  if (change === 'unchanged') {
    expect(second[2]).toBe(first[2])
  } else {
    expect(second[2]).not.toBe(first[2])
  }
  expect(second[4]).toBe(retryFile)
  if (change === 'file') {
    expect(second[4]).not.toBe(file)
  }
  expect(sender.hasDraft.value).toBe(false)
  expect(sender.sendError.value).toBeNull()
})

test('recovers unchanged text from history without sending it again', async () => {
  const { sender, options, request } = createSender()
  sender.draft.value = 'Привет'
  request.mockRejectedValueOnce(new TypeError('Network error'))
  await sender.send()
  const [, text, uuid] = request.mock.calls[0]
  const message = savedMessage(uuid, text)
  options.refreshMessages.mockResolvedValueOnce([message])

  await sender.refreshHistory()
  expect(request).toHaveBeenCalledOnce()
  expect(options.applySentMessage).not.toHaveBeenCalled()
  expect(sender.sendRecovered.value).toBe(true)
  expect(sender.hasDraft.value).toBe(false)
  expect(sender.sendError.value).toBeNull()
})

test.each([
  { filename: 'photo.png', mimeType: 'image/png' },
  { filename: 'report.pdf', mimeType: 'application/pdf' },
  { filename: 'report.docx', mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' },
])('verifies the original $filename with the same UUID and file while preserving a new draft', async ({ filename, mimeType }) => {
  const { sender, options, request } = createSender()
  const original = new File(['original file'], filename, { type: mimeType })
  const replacement = new File(['new file'], original.name, { type: original.type })
  sender.selectedFile.value = original
  sender.draft.value = 'Исходная подпись'
  request.mockRejectedValueOnce(new TypeError('Network error'))
  await sender.send()
  const [, caption, uuid] = request.mock.calls[0]
  const message = { ...savedMessage(uuid, 'Изменено'), edited_at: '2026-12-15T10:05:00Z' }
  options.refreshMessages.mockResolvedValueOnce([message])
  request.mockResolvedValueOnce({ status: 'sent', message })
  sender.selectedFile.value = replacement
  sender.draft.value = 'Другой черновик'

  await sender.refreshHistory()
  expect(request.mock.calls[1]).toEqual(request.mock.calls[0])
  expect(request.mock.calls[1][1]).toBe(caption)
  expect(request.mock.calls[1][4]).toBe(original)
  expect(options.applySentMessage).toHaveBeenCalledWith(message, 7, true)
  expect(sender.selectedFile.value).toBe(replacement)
  expect(sender.draft.value).toBe('Другой черновик')
  expect(sender.sendRecovered.value).toBe(true)
})

test('removes a recovered message that was deleted and retains the draft', async () => {
  const { sender, options, request } = createSender()
  sender.draft.value = 'Исходный текст'
  request.mockRejectedValueOnce(new TypeError('Network error'))
  await sender.send()
  const [, text, uuid] = request.mock.calls[0]
  const message = { ...savedMessage(uuid, text), edited_at: '2026-12-15T10:05:00Z' }
  options.refreshMessages.mockResolvedValueOnce([message])
  request.mockResolvedValueOnce({ status: 'deleted' })

  await sender.refreshHistory()
  expect(options.removeDeletedMessage).toHaveBeenCalledWith(message.id)
  expect(sender.draft.value).toBe(text)
  expect(sender.sendError.value).toBe('deleted')
  expect(sender.sendRecovered.value).toBe(false)
})

test('ignores a late response after aborting the history controller', async () => {
  const { sender, options, request, controller } = createSender()
  let resolve!: (result: SendResult) => void
  request.mockReturnValueOnce(new Promise((complete) => { resolve = complete }))
  sender.draft.value = 'Привет'
  const pending = sender.send()
  const [, text, uuid] = request.mock.calls[0]
  controller.abort()
  resolve({ status: 'sent', message: savedMessage(uuid, text) })
  await pending

  expect(options.applySentMessage).not.toHaveBeenCalled()
  expect(sender.draft.value).toBe(text)
  expect(sender.isSending.value).toBe(false)
  await sender.send()
  expect(request).toHaveBeenCalledOnce()
})
