import { apiClient } from '../../shared/api/client'
import { openEventStream } from '../../shared/api/events'
import type { components, operations } from '../../shared/api/schema'

export type ConversationMessage = components['schemas']['ConversationMessageResponse']
export type ConversationMessageFile = components['schemas']['ConversationMessageFileResponse']
export type ConversationMessagePage = components['schemas']['ConversationMessagePageResponse']
export type MessageHistoryCursor = { before_id: number } | { after_id: number }
export type MessageDeletionScope = operations['deleteConversationMessage']['parameters']['query']['scope']

const fileMimeTypes = new Map([
  ['.jpg', 'image/jpeg'],
  ['.jpeg', 'image/jpeg'],
  ['.png', 'image/png'],
  ['.pdf', 'application/pdf'],
])

type SendMessageResult =
  | { status: 'sent'; message: ConversationMessage }
  | { status: 'session-expired' | 'invalid-message' | 'invalid-file' | 'too-large' | 'unavailable' | 'conflict' | 'deleted' }
type EditMessageResult =
  | { status: 'edited'; message: ConversationMessage }
  | { status: 'session-expired' | 'invalid-message' | 'forbidden' | 'not-found' }

export async function listConversationMessages(
  conversationId: number,
  signal: AbortSignal,
  cursor?: MessageHistoryCursor,
): Promise<ConversationMessagePage | null> {
  const { data, response } = await apiClient.GET('/conversations/{id}/messages', {
    params: { path: { id: conversationId }, query: cursor },
    signal,
  })

  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Conversation history request failed with HTTP ${response.status}`)
  }
  if (!isConversationMessagePage(data)) {
    throw new Error('Unexpected conversation history response')
  }

  return data
}

export async function reconcileConversationMessages(
  conversationId: number,
  messageIds: readonly number[],
  signal: AbortSignal,
): Promise<{ messages: ConversationMessage[]; deletedIds: number[] } | null> {
  const ids = [...new Set(messageIds)].sort((first, second) => first - second)
  const messages: ConversationMessage[] = []
  const deletedIds: number[] = []
  let index = 0

  while (index < ids.length) {
    const afterId = ids[index] - 1
    const page = await listConversationMessages(conversationId, signal, { after_id: afterId })
    if (page === null) {
      return null
    }

    const visibleMessages = new Map<number, ConversationMessage>()
    let lastId = afterId
    for (const message of page.messages) {
      if (message.conversation_id !== conversationId || !Number.isInteger(message.id) || message.id <= lastId) {
        throw new Error('Unexpected message history order')
      }
      visibleMessages.set(message.id, message)
      lastId = message.id
    }
    if (page.next_cursor !== null && (lastId === afterId || page.next_cursor !== lastId)) {
      throw new Error('Unexpected message history cursor')
    }

    // Check only cached IDs covered by this page. Jump over unloaded ranges.
    while (index < ids.length && (page.next_cursor === null || ids[index] <= lastId)) {
      const message = visibleMessages.get(ids[index])
      if (message) {
        messages.push(message)
      } else {
        deletedIds.push(ids[index])
      }
      index++
    }
  }

  return { messages, deletedIds }
}

export async function loadConversationMessageContext(
  conversationId: number,
  messageId: number,
  signal: AbortSignal,
): Promise<ConversationMessage[] | 'session-expired' | 'not-found'> {
  const [older, newer] = await Promise.all([
    listConversationMessages(conversationId, signal, { before_id: messageId }),
    listConversationMessages(conversationId, signal, { after_id: messageId - 1 }),
  ])

  if (older === null || newer === null) {
    return 'session-expired'
  }
  if (newer.messages[0]?.id !== messageId) {
    return 'not-found'
  }

  return [...older.messages].reverse().concat(newer.messages)
}

export async function searchConversationMessages(
  conversationId: number,
  query: string,
  signal: AbortSignal,
  beforeId?: number,
): Promise<ConversationMessagePage | 'session-expired' | 'invalid-query' | 'not-found'> {
  const { data, response } = await apiClient.GET('/conversations/{id}/messages/search', {
    params: { path: { id: conversationId }, query: { q: query, before_id: beforeId } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 400) {
    return 'invalid-query'
  }
  if (response.status === 404) {
    return 'not-found'
  }
  if (!response.ok) {
    throw new Error(`Message search request failed with HTTP ${response.status}`)
  }
  if (!isConversationMessagePage(data)) {
    throw new Error('Unexpected message search response')
  }

  return data
}

function isConversationMessagePage(data: ConversationMessagePage | undefined): data is ConversationMessagePage {
  return Array.isArray(data?.messages) &&
    (data.next_cursor === null || (Number.isInteger(data.next_cursor) && data.next_cursor > 0))
}

export function openConversationEvents(conversationId: number): EventSource | null {
  return openEventStream(`/api/conversations/${conversationId}/events`)
}

export async function advanceConversationReadMarker(
  conversationId: number,
  messageId: number,
  signal: AbortSignal,
): Promise<'saved' | 'session-expired'> {
  const { response } = await apiClient.PUT('/conversations/{id}/messages/read-marker', {
    params: { path: { id: conversationId } },
    body: { message_id: messageId },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status !== 204) {
    throw new Error(`Read marker request failed with HTTP ${response.status}`)
  }

  return 'saved'
}

export function getConversationMessageFileUrl(conversationId: number, messageId: number, fileId: number): string {
  return `/api/conversations/${conversationId}/messages/${messageId}/files/${fileId}`
}

function createMessageFileUploadBody(body: components['schemas']['ConversationMessageRequest'], file: File) {
  const formData = new FormData()
  formData.append('client_message_id', body.client_message_id)
  formData.append('text', body.text)
  formData.append('file', file, file.name)

  return {
    body: { ...body, file: file.name },
    bodySerializer: () => formData,
  }
}

export async function sendConversationMessage(
  conversationId: number,
  text: string,
  clientMessageId: string,
  signal: AbortSignal,
  file?: File,
): Promise<SendMessageResult> {
  // FormData serializes line breaks in text fields as CRLF.
  const requestText = file === undefined ? text : text.replace(/\r\n|\r|\n/g, '\r\n')
  const body = { text: requestText, client_message_id: clientMessageId }
  const { data, response } = await apiClient.POST('/conversations/{id}/messages', {
    params: { path: { id: conversationId } },
    ...(file === undefined ? { body } : createMessageFileUploadBody(body, file)),
    signal,
  })

  if (response.status === 401) {
    return { status: 'session-expired' }
  }
  if (file !== undefined && response.status === 413) {
    return { status: 'too-large' }
  }
  if (file !== undefined && (response.status === 400 || response.status === 415)) {
    return { status: 'invalid-file' }
  }
  if (response.status === 400 || response.status === 413) {
    return { status: 'invalid-message' }
  }
  if (response.status === 404) {
    return { status: 'unavailable' }
  }
  if (response.status === 409) {
    return { status: 'conflict' }
  }
  if (response.status === 410) {
    return { status: 'deleted' }
  }
  if (response.status !== 201 || data?.kind !== 'sent' || data.conversation_id !== conversationId ||
    data.client_message_id !== clientMessageId || typeof data.text !== 'string' ||
    (data.edited_at === undefined && data.text !== body.text) ||
    (data.edited_at !== undefined && (typeof data.edited_at !== 'string' || Number.isNaN(Date.parse(data.edited_at))))) {
    throw new Error(`Unexpected message response (HTTP ${response.status})`)
  }

  if (file === undefined) {
    if (data.file !== undefined) {
      throw new Error('Unexpected file in text message response')
    }
  } else {
    const uploadedFile = data.file
    const extension = file.name.slice(file.name.lastIndexOf('.')).toLowerCase()
    const expectedMimeType = fileMimeTypes.get(extension)
    if (!uploadedFile || !Number.isInteger(uploadedFile.id) || uploadedFile.id <= 0 ||
      uploadedFile.filename !== file.name || uploadedFile.size !== file.size ||
      expectedMimeType === undefined || uploadedFile.mime_type !== expectedMimeType ||
      !uploadedFile.metadata || typeof uploadedFile.metadata !== 'object' || Array.isArray(uploadedFile.metadata)) {
      throw new Error('Unexpected message file response')
    }
  }

  return { status: 'sent', message: data }
}

export async function editConversationMessage(
  conversationId: number,
  messageId: number,
  text: string,
  signal: AbortSignal,
): Promise<EditMessageResult> {
  const { data, response } = await apiClient.PATCH('/conversations/{id}/messages/{message_id}', {
    params: { path: { id: conversationId, message_id: messageId } },
    body: { text },
    signal,
  })

  switch (response.status) {
    case 400:
    case 413:
      return { status: 'invalid-message' }
    case 401:
      return { status: 'session-expired' }
    case 403:
      return { status: 'forbidden' }
    case 404:
      return { status: 'not-found' }
  }
  if (response.status !== 200 || data?.kind !== 'sent' || data.id !== messageId ||
    data.conversation_id !== conversationId || data.text !== text ||
    !Number.isInteger(data.sender_user_id) || data.sender_user_id <= 0 ||
    typeof data.client_message_id !== 'string' || data.client_message_id.length === 0 ||
    typeof data.created_at !== 'string' || Number.isNaN(Date.parse(data.created_at)) ||
    (data.edited_at !== undefined && (typeof data.edited_at !== 'string' || Number.isNaN(Date.parse(data.edited_at))))) {
    throw new Error(`Unexpected message editing response (HTTP ${response.status})`)
  }

  return { status: 'edited', message: data }
}

export async function deleteConversationMessage(
  conversationId: number,
  messageId: number,
  scope: MessageDeletionScope,
  signal: AbortSignal,
): Promise<'deleted' | 'invalid' | 'session-expired' | 'forbidden' | 'not-found'> {
  const { response } = await apiClient.DELETE('/conversations/{id}/messages/{message_id}', {
    params: { path: { id: conversationId, message_id: messageId }, query: { scope } },
    signal,
  })

  switch (response.status) {
    case 204:
      return 'deleted'
    case 400:
      return 'invalid'
    case 401:
      return 'session-expired'
    case 403:
      return 'forbidden'
    case 404:
      return 'not-found'
    default:
      throw new Error(`Message deletion request failed with HTTP ${response.status}`)
  }
}
