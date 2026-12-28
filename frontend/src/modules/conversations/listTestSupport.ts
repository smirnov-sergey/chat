import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, vi } from 'vitest'
import ConversationList from './ConversationList.vue'
import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'

export function setupListTests() {
  enableAutoUnmount(afterEach)
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
}

export function mountList() {
  return mount(ConversationList, { props: { currentUserId: 1, currentUsername: 'alice' } })
}

export const aliceConversation = {
  id: 8,
  type: 'direct',
  title: 'Алиса',
  created_at: '2026-12-14T10:00:00Z',
  last_message: null,
  has_unread: false,
} satisfies ConversationSummary

export const favoritesConversation = {
  id: 6,
  type: 'personal',
  title: 'Избранное',
  created_at: '2026-12-13T10:00:00Z',
  last_message: null,
  has_unread: false,
} satisfies ConversationSummary

export const groupConversation = {
  ...favoritesConversation,
  id: 9,
  type: 'group',
  title: 'Команда',
} satisfies ConversationSummary

export function message(id: number, conversationId: number, text: string): ConversationMessage {
  return {
    id,
    conversation_id: conversationId,
    sender_user_id: 1,
    kind: 'sent',
    text,
    created_at: '2026-12-15T10:00:00Z',
  }
}
