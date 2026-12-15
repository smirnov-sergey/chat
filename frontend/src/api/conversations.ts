import { apiClient } from './client'
import type { components } from './schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']
export type ConversationMessage = components['schemas']['ConversationMessageResponse']
type ConversationMessagePage = components['schemas']['ConversationMessagePageResponse']

type DirectConversationStatus = 'ready' | 'session-expired' | 'invalid-recipient' | 'not-found'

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

export async function listConversationMessages(
  conversationId: number,
  signal: AbortSignal,
): Promise<ConversationMessagePage | null> {
  const { data, response } = await apiClient.GET('/conversations/{id}/messages', {
    params: { path: { id: conversationId } },
    signal,
  })

  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Conversation history request failed with HTTP ${response.status}`)
  }
  if (!Array.isArray(data?.messages)) {
    throw new Error('Unexpected conversation history response')
  }

  return data
}
