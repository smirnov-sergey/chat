import { onScopeDispose, readonly, ref } from 'vue'
import { listConversationPage, type ConversationListCursor, type ConversationSummary } from './api'

type ListState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; conversations: ConversationSummary[]; nextCursor: ConversationListCursor | null }

export function useConversationList(onSessionExpired: () => void, listPage = listConversationPage) {
  const state = ref<ListState>({ status: 'loading' })
  const isLoading = ref(false)
  const refreshFailed = ref(false)
  const moreLoadFailed = ref(false)
  let activeRequest: AbortController | undefined
  let loadedPages = 0
  let seenCursors = new Set<string>()

  async function loadPages(append: boolean, targetId?: number): Promise<boolean> {
    activeRequest?.abort()
    const request = new AbortController()
    activeRequest = request
    isLoading.value = true
    moreLoadFailed.value = false
    if (!append) {
      refreshFailed.value = false
    }
    const previous = state.value
    if (previous.status !== 'ready') {
      state.value = { status: 'loading' }
    }

    const conversations = new Map<number, ConversationSummary>()
    let cursor: ConversationListCursor | null = null
    if (append && previous.status === 'ready') {
      for (const conversation of previous.conversations) {
        conversations.set(conversation.id, conversation)
      }
      cursor = previous.nextCursor
    }
    const cursors = append ? new Set(seenCursors) : new Set<string>()
    const pagesToLoad = append ? 1 : Math.max(loadedPages, 1)
    let fetchedPages = 0

    try {
      do {
        const page = await listPage(request.signal, cursor ?? undefined)
        if (request.signal.aborted) {
          return false
        }
        if (page === null) {
          onSessionExpired()
          return false
        }
        for (const conversation of page.conversations) {
          if (!conversations.has(conversation.id)) {
            conversations.set(conversation.id, conversation)
          }
        }
        cursor = page.next_cursor
        if (cursor !== null) {
          const key = `${cursor.activity_at}/${cursor.id}`
          if (cursors.has(key)) {
            throw new Error('Conversation list cursor did not advance')
          }
          cursors.add(key)
        }
        fetchedPages++
      } while (cursor !== null && (fetchedPages < pagesToLoad ||
        (targetId !== undefined && !conversations.has(targetId))))

      state.value = { status: 'ready', conversations: [...conversations.values()], nextCursor: cursor }
      loadedPages = append ? loadedPages + fetchedPages : fetchedPages
      seenCursors = cursors
      return true
    } catch {
      if (!request.signal.aborted) {
        if (append) {
          moreLoadFailed.value = true
        } else if (previous.status === 'ready') {
          refreshFailed.value = true
        } else {
          state.value = { status: 'error' }
        }
      }
      return false
    } finally {
      if (activeRequest === request) {
        activeRequest = undefined
        isLoading.value = false
      }
    }
  }

  function load(targetId?: number) {
    return loadPages(false, targetId)
  }

  function loadMore() {
    if (activeRequest || state.value.status !== 'ready' || state.value.nextCursor === null) {
      return Promise.resolve(false)
    }
    return loadPages(true)
  }

  onScopeDispose(() => activeRequest?.abort())

  return {
    state: readonly(state),
    isLoading: readonly(isLoading),
    refreshFailed: readonly(refreshFailed),
    moreLoadFailed: readonly(moreLoadFailed),
    load,
    loadMore,
  }
}
