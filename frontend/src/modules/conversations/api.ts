import { apiClient } from '../../shared/api/client'
import { openEventStream } from '../../shared/api/events'
import type { components } from '../../shared/api/schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']
type ConversationListCursor = components['schemas']['ConversationListCursorResponse']
type ConversationListPage = components['schemas']['ConversationListPageResponse']

type DirectConversationStatus = 'ready' | 'session-expired' | 'invalid-recipient' | 'not-found'

export async function listConversations(signal: AbortSignal): Promise<ConversationSummary[] | null> {
  const conversations = new Map<number, ConversationSummary>()
  const seenCursors = new Set<string>()
  let cursor: ConversationListCursor | null = null
  do {
    const query: { before_id: number; before_activity_at: string } | undefined = cursor === null
      ? undefined
      : { before_id: cursor.id, before_activity_at: cursor.activity_at }
    const { data, response }: { data?: ConversationListPage; response: Response } = await apiClient.GET('/conversations', {
      params: { query },
      signal,
    })
    if (response.status === 401) {
      return null
    }
    if (!response.ok) {
      throw new Error(`Conversation list request failed with HTTP ${response.status}`)
    }
    if (!Array.isArray(data?.conversations) || (data.next_cursor !== null &&
      (!Number.isInteger(data.next_cursor?.id) || data.next_cursor.id <= 0 ||
        typeof data.next_cursor.activity_at !== 'string' || Number.isNaN(Date.parse(data.next_cursor.activity_at))))) {
      throw new Error('Unexpected conversation list response')
    }
    for (const conversation of data.conversations) {
      if (!conversations.has(conversation.id)) {
        conversations.set(conversation.id, conversation)
      }
    }
    cursor = data.next_cursor
    if (cursor !== null) {
      const key = `${cursor.activity_at}/${cursor.id}`
      if (seenCursors.has(key) || data.conversations.length === 0) {
        throw new Error('Conversation list cursor did not advance')
      }
      seenCursors.add(key)
    }
  } while (cursor !== null)

  return [...conversations.values()]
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
