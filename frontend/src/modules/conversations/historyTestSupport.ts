import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'
import { currentUser } from '../../test/currentUser'
import { stubDialog } from '../../test/stubDialog'

export function setupHistoryTests() {
  enableAutoUnmount(afterEach)
  afterEach(() => vi.unstubAllGlobals())
  afterEach(() => vi.restoreAllMocks())
  let restoreDialog: () => void
  beforeAll(() => { restoreDialog = stubDialog() })
  afterAll(() => restoreDialog())
}

export const draft = ' Привет!\nКак дела? '

export const savedMessage = {
  id: 12,
  conversation_id: 8,
  sender_user_id: 1,
  kind: 'sent',
  text: draft,
  created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage

export const editedMessage = {
  ...savedMessage,
  client_message_id: '98b70985-cc56-4df5-b39f-b951a9976712',
  text: ' Исправленный текст ',
  edited_at: '2026-12-15T10:05:00Z',
}

export const messageImageFile = {
  id: 21,
  filename: 'photo.png',
  size: 128,
  mime_type: 'image/png',
  metadata: { image_width: 256, image_height: 128 },
}

export const savedReadMarker = () => Promise.resolve(new Response(null, { status: 204 }))

export const incomingForReading = { ...savedMessage, sender_user_id: 2 }

export function stubVisibleMessages(isVisible = (_id: number) => true) {
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
    queueMicrotask(() => callback(0))
    return 1
  })
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(200)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const id = this.dataset.readableMessageId
    return new DOMRect(0, id && !isVisible(Number(id)) ? 250 : 0, 100, 40)
  })
}

export function stubFetch(
  messages: ConversationMessage[] = [],
  nextCursor: number | null = null,
  saveReadMarker: (request: Request) => Promise<Response> = savedReadMarker,
) {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages, next_cursor: nextCursor }))
  vi.stubGlobal('fetch', (request: Request) =>
    new URL(request.url).pathname.endsWith('/read-marker')
      ? saveReadMarker(request)
      : fetchMock(request),
  )
  return fetchMock
}

export const historyProps = {
  conversationId: 8,
  currentUserId: currentUser.id,
  currentUsername: currentUser.username,
  title: 'Алиса',
}

export async function openHistory(isVisible = true, conversationType: ConversationSummary['type'] = 'direct') {
  const wrapper = mount(ConversationHistory, { props: { ...historyProps, conversationType, isVisible } })
  await flushPromises()
  return wrapper
}
