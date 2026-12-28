import { apiClient } from './client'
import type { components, operations } from './schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']
export type ConversationMessage = components['schemas']['ConversationMessageResponse']
export type ConversationMessageFile = components['schemas']['ConversationMessageFileResponse']
export type GroupInvitation = components['schemas']['ConversationGroupInvitationResponse']
export type GroupMember = components['schemas']['ConversationGroupMemberResponse']
export type GroupInvitationAnswer =
  components['schemas']['ConversationGroupInvitationUpdateRequest']['status']
export type ConversationMessagePage = components['schemas']['ConversationMessagePageResponse']
export type MessageHistoryCursor = { before_id: number } | { after_id: number }
export type MessageDeletionScope = operations['deleteConversationMessage']['parameters']['query']['scope']

type DirectConversationStatus = 'ready' | 'session-expired' | 'invalid-recipient' | 'not-found'
type SendMessageResult =
  | { status: 'sent'; message: ConversationMessage }
  | { status: 'session-expired' | 'invalid-message' | 'invalid-file' | 'too-large' | 'unavailable' | 'conflict' | 'deleted' }
type EditMessageResult =
  | { status: 'edited'; message: ConversationMessage }
  | { status: 'session-expired' | 'invalid-message' | 'forbidden' | 'not-found' }

export async function listConversations(signal: AbortSignal): Promise<ConversationSummary[] | null> {
  const { data, response } = await apiClient.GET('/conversations', { signal })
  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Conversation list request failed with HTTP ${response.status}`)
  }
  if (!Array.isArray(data)) {
    throw new Error('Unexpected conversation list response')
  }

  return data
}

export async function listPendingGroupInvitations(
  signal: AbortSignal,
): Promise<GroupInvitation[] | null> {
  const { data, response } = await apiClient.GET('/conversations/invitations', { signal })

  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Group invitations request failed with HTTP ${response.status}`)
  }
  if (!Array.isArray(data)) {
    throw new Error('Unexpected group invitations response')
  }

  return data
}

export async function respondToGroupInvitation(
  conversationId: number,
  answer: GroupInvitationAnswer,
  signal: AbortSignal,
): Promise<'saved' | 'session-expired' | 'not-found' | 'conflict'> {
  const { response } = await apiClient.PATCH('/conversations/invitations/{id}', {
    params: { path: { id: conversationId } },
    body: { status: answer },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 404) {
    return 'not-found'
  }
  if (response.status === 409) {
    return 'conflict'
  }
  if (response.status !== 204) {
    throw new Error(`Group invitation response failed with HTTP ${response.status}`)
  }

  return 'saved'
}

export async function createDirectConversation(
  recipientUsername: string,
  signal: AbortSignal,
): Promise<DirectConversationStatus> {
  const { data, response } = await apiClient.POST('/conversations/direct', {
    body: { recipient_username: recipientUsername },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 400) {
    return 'invalid-recipient'
  }
  if (response.status === 404) {
    return 'not-found'
  }
  if (!response.ok || data?.type !== 'direct') {
    throw new Error(`Unexpected direct conversation response (HTTP ${response.status})`)
  }

  return 'ready'
}

export async function createPersonalConversation(signal: AbortSignal): Promise<number | null> {
  const { data, response } = await apiClient.POST('/conversations/personal', { signal })

  if (response.status === 401) {
    return null
  }
  if (!response.ok || data?.type !== 'personal' || typeof data.id !== 'number') {
    throw new Error(`Unexpected personal conversation response (HTTP ${response.status})`)
  }

  return data.id
}

export async function createGroupConversation(
  body: components['schemas']['ConversationGroupRequest'],
  signal: AbortSignal,
): Promise<number | null | 'invalid-group' | 'invitee-not-found'> {
  const { data, response } = await apiClient.POST('/conversations/group', { body, signal })

  if (response.status === 401) {
    return null
  }
  if (response.status === 400 || response.status === 413) {
    return 'invalid-group'
  }
  if (response.status === 404) {
    return 'invitee-not-found'
  }
  if (response.status !== 201 || data?.type !== 'group' || typeof data.id !== 'number') {
    throw new Error(`Unexpected group conversation response (HTTP ${response.status})`)
  }

  return data.id
}

export async function getGroupOwnerId(
  conversationId: number,
  signal: AbortSignal,
): Promise<number | null> {
  const { data, response } = await apiClient.GET('/conversations/{id}/group', {
    params: { path: { id: conversationId } },
    signal,
  })
  if (response.status === 401) {
    return null
  }
  if (!response.ok || data?.type !== 'group' || typeof data.owner_user_id !== 'number') {
    throw new Error(`Group details request failed with HTTP ${response.status}`)
  }

  return data.owner_user_id
}

export async function listGroupMembers(
  conversationId: number,
  signal: AbortSignal,
): Promise<GroupMember[] | 'session-expired' | 'not-found'> {
  const { data, response } = await apiClient.GET('/conversations/{id}/group/members', {
    params: { path: { id: conversationId } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 404) {
    return 'not-found'
  }
  if (response.status !== 200 || !Array.isArray(data)) {
    throw new Error(`Group members request failed with HTTP ${response.status}`)
  }

  return data
}

export async function removeGroupMember(
  conversationId: number,
  memberId: number,
  signal: AbortSignal,
): Promise<'removed' | 'not-found' | 'session-expired' | 'forbidden' | 'owner-cannot-leave'> {
  const { response } = await apiClient.DELETE('/conversations/{id}/members/{user_id}', {
    params: { path: { id: conversationId, user_id: memberId } },
    signal,
  })

  switch (response.status) {
    case 204:
      return 'removed'
    case 401:
      return 'session-expired'
    case 403:
      return 'forbidden'
    case 404:
      return 'not-found'
    case 409:
      return 'owner-cannot-leave'
    default:
      throw new Error(`Group member removal failed with HTTP ${response.status}`)
  }
}

export async function transferGroupOwnership(
  conversationId: number,
  newOwnerId: number,
  signal: AbortSignal,
): Promise<'transferred' | 'session-expired' | 'forbidden' | 'not-found'> {
  const { data, response } = await apiClient.PUT('/conversations/{id}/group/owner', {
    params: { path: { id: conversationId } },
    body: { user_id: newOwnerId },
    signal,
  })

  switch (response.status) {
    case 401:
      return 'session-expired'
    case 403:
      return 'forbidden'
    case 404:
      return 'not-found'
  }
  if (response.status !== 200 || data?.type !== 'group' || data.owner_user_id !== newOwnerId) {
    throw new Error(`Unexpected group ownership transfer response (HTTP ${response.status})`)
  }

  return 'transferred'
}

type RenameGroupResult =
  | { status: 'renamed'; name: string }
  | { status: 'session-expired' | 'forbidden' | 'not-found' | 'invalid-name' }

export async function renameGroup(
  conversationId: number,
  name: string,
  signal: AbortSignal,
): Promise<RenameGroupResult> {
  const { data, response } = await apiClient.PATCH('/conversations/{id}/group/name', {
    params: { path: { id: conversationId } },
    body: { name },
    signal,
  })

  switch (response.status) {
    case 401:
      return { status: 'session-expired' }
    case 403:
      return { status: 'forbidden' }
    case 404:
      return { status: 'not-found' }
    case 400:
    case 413:
      return { status: 'invalid-name' }
  }
  if (response.status !== 200 || data?.type !== 'group' || typeof data.name !== 'string') {
    throw new Error(`Unexpected group rename response (HTTP ${response.status})`)
  }

  return { status: 'renamed', name: data.name }
}

export async function inviteGroupUsers(
  conversationId: number,
  usernames: string[],
  signal: AbortSignal,
): Promise<'processed' | 'session-expired' | 'forbidden' | 'not-found' | 'invalid'> {
  const { response } = await apiClient.POST('/conversations/{id}/invitations', {
    params: { path: { id: conversationId } },
    body: { usernames },
    signal,
  })
  switch (response.status) {
    case 204:
      return 'processed'
    case 401:
      return 'session-expired'
    case 403:
      return 'forbidden'
    case 404:
      return 'not-found'
    case 400:
    case 413:
      return 'invalid'
    default:
      throw new Error(`Group invitations request failed with HTTP ${response.status}`)
  }
}

export async function createGroupInvite(
  conversationId: number,
  signal: AbortSignal,
): Promise<{ status: 'created'; token: string } | { status: 'session-expired' | 'forbidden' }> {
  const { data, response } = await apiClient.POST('/conversations/{id}/invite', {
    params: { path: { id: conversationId } },
    signal,
  })

  if (response.status === 401) {
    return { status: 'session-expired' }
  }
  if (response.status === 403) {
    return { status: 'forbidden' }
  }
  if (!response.ok || typeof data?.token !== 'string' || data.token === '') {
    throw new Error(`Group invite link request failed with HTTP ${response.status}`)
  }

  return { status: 'created', token: data.token }
}

export async function revokeGroupInvite(
  conversationId: number,
  signal: AbortSignal,
): Promise<'revoked' | 'session-expired' | 'forbidden'> {
  const { response } = await apiClient.DELETE('/conversations/{id}/invite', {
    params: { path: { id: conversationId } },
    signal,
  })

  switch (response.status) {
    case 204:
      return 'revoked'
    case 401:
      return 'session-expired'
    case 403:
      return 'forbidden'
    default:
      throw new Error(`Group invite revocation failed with HTTP ${response.status}`)
  }
}

export async function joinGroupByInvite(
  token: string,
  signal: AbortSignal,
): Promise<{ status: 'joined'; conversationId: number } | { status: 'session-expired' | 'invalid-link' | 'full' }> {
  const { data, response } = await apiClient.POST('/conversations/join', {
    body: { token },
    signal,
  })

  switch (response.status) {
    case 401:
      return { status: 'session-expired' }
    case 400:
    case 404:
    case 413:
      return { status: 'invalid-link' }
    case 409:
      return { status: 'full' }
  }
  if (response.status !== 200 || data?.type !== 'group' || typeof data.id !== 'number') {
    throw new Error(`Unexpected group join response (HTTP ${response.status})`)
  }

  return { status: 'joined', conversationId: data.id }
}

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

export async function listGroupMessageReaders(
  conversationId: number,
  messageId: number,
  signal: AbortSignal,
): Promise<GroupMember[] | 'session-expired' | 'not-found'> {
  const { data, response } = await apiClient.GET('/conversations/{id}/messages/{message_id}/readers', {
    params: { path: { id: conversationId, message_id: messageId } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 404) {
    return 'not-found'
  }
  if (response.status !== 200 || !Array.isArray(data)) {
    throw new Error(`Group message readers request failed with HTTP ${response.status}`)
  }

  return data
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

export function openConversationListEvents(): EventSource | null {
  return openEventStream('/api/conversations/events')
}

function openEventStream(path: string): EventSource | null {
  return typeof EventSource === 'undefined' ? null : new EventSource(path)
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
    if (!uploadedFile || !Number.isInteger(uploadedFile.id) || uploadedFile.id <= 0 ||
      uploadedFile.filename !== file.name || uploadedFile.size !== file.size ||
      (uploadedFile.mime_type !== 'image/jpeg' && uploadedFile.mime_type !== 'image/png') ||
      !uploadedFile.metadata) {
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
