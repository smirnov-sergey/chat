import { apiClient } from './client'
import type { components } from './schema'

export type ConversationSummary = components['schemas']['ConversationListItemResponse']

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
