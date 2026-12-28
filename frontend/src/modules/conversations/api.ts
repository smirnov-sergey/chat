import { apiClient } from '../../shared/api/client'
import { openEventStream } from '../../shared/api/events'
import type { components } from '../../shared/api/schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']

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

export function openConversationListEvents(): EventSource | null {
  return openEventStream('/api/conversations/events')
}
