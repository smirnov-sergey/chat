import { apiClient } from '../../shared/api/client'
import { openEventStream } from '../../shared/api/events'
import type { components } from '../../shared/api/schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']
export type ConversationListPage = components['schemas']['ConversationListPageResponse']
export type ConversationListCursor = NonNullable<ConversationListPage['next_cursor']>

type DirectConversationStatus = 'ready' | 'session-expired' | 'invalid-recipient' | 'not-found'

export async function listConversationPage(
  signal: AbortSignal,
  cursor?: ConversationListCursor,
): Promise<ConversationListPage | null> {
  const { data, response } = await apiClient.GET('/conversations', {
    params: {
      query: cursor ? { before_id: cursor.id, before_activity_at: cursor.activity_at } : undefined,
    },
    signal,
  })
  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Conversation list request failed with HTTP ${response.status}`)
  }
  if (!Array.isArray(data?.conversations)) {
    throw new Error('Unexpected conversation list response')
  }
  const next = data.next_cursor
  if (next !== null && (!Number.isInteger(next?.id) || next.id <= 0 ||
      typeof next.activity_at !== 'string' || Number.isNaN(Date.parse(next.activity_at)))) {
    throw new Error('Unexpected conversation list response')
  }
  if (next !== null && (data.conversations.length === 0 ||
      (next.id === cursor?.id && next.activity_at === cursor.activity_at))) {
    throw new Error('Conversation list cursor did not advance')
  }
  return data
}

export async function listConversations(signal: AbortSignal): Promise<ConversationSummary[] | null> {
  const conversations = new Map<number, ConversationSummary>()
  const seenCursors = new Set<string>()
  let cursor: ConversationListCursor | null = null
  do {
    const data = await listConversationPage(signal, cursor ?? undefined)
    if (data === null) {
      return null
    }
    for (const conversation of data.conversations) {
      if (!conversations.has(conversation.id)) {
        conversations.set(conversation.id, conversation)
      }
    }
    cursor = data.next_cursor
    if (cursor !== null) {
      const key = `${cursor.activity_at}/${cursor.id}`
      if (seenCursors.has(key)) {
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
