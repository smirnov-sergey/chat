import { onMounted, onScopeDispose, readonly, ref, watch, type Ref } from 'vue'
import { advanceConversationReadMarker } from './messagesApi'

type ReadMarkerOptions = {
  conversationId: number
  historyBody: Readonly<Ref<HTMLElement | null>>
  isVisible: () => boolean
  onSessionExpired: () => void
}

export function useReadMarker(options: ReadMarkerOptions, advanceReadMarker = advanceConversationReadMarker) {
  const controller = new AbortController()
  const isPageVisible = ref(document.visibilityState !== 'hidden')
  const readMarkerFailed = ref(false)
  let confirmedReadId = 0
  let visibleReadId = 0
  let readFrame: number | undefined
  let savingReadMarker = false

  function canRead() {
    return options.isVisible() && isPageVisible.value && !controller.signal.aborted
  }

  function updatePageVisibility() {
    isPageVisible.value = document.visibilityState !== 'hidden'
  }

  function scheduleVisibleReadMarker() {
    if (readFrame !== undefined || !canRead()) {
      return
    }

    readFrame = window.requestAnimationFrame(() => {
      readFrame = undefined
      const history = options.historyBody.value
      if (!history || !canRead()) {
        return
      }

      const bounds = history.getBoundingClientRect()
      const top = Math.max(bounds.top + history.clientTop, 0)
      const bottom = Math.min(bounds.top + history.clientTop + history.clientHeight, window.innerHeight)
      if (bottom <= top) {
        return
      }

      let latestVisibleId = visibleReadId
      for (const message of history.querySelectorAll<HTMLElement>('[data-readable-message-id]')) {
        const id = Number(message.dataset.readableMessageId)
        if (id <= latestVisibleId) {
          continue
        }
        const rect = message.getBoundingClientRect()
        if (rect.top >= bottom) {
          break
        }
        if (rect.height > 0 && rect.bottom > top) {
          latestVisibleId = id
        }
      }
      if (latestVisibleId > visibleReadId) {
        visibleReadId = latestVisibleId
        void saveReadMarker()
      }
    })
  }

  async function saveReadMarker() {
    if (savingReadMarker || !canRead()) {
      return
    }

    savingReadMarker = true
    readMarkerFailed.value = false
    try {
      while (canRead() && visibleReadId > confirmedReadId) {
        const messageId = visibleReadId
        const result = await advanceReadMarker(options.conversationId, messageId, controller.signal)
        if (controller.signal.aborted) {
          return
        }
        if (result === 'session-expired') {
          options.onSessionExpired()
          return
        }
        confirmedReadId = messageId
      }
    } catch {
      if (!controller.signal.aborted) {
        readMarkerFailed.value = true
      }
    } finally {
      savingReadMarker = false
    }
  }

  function resumeReadMarker() {
    scheduleVisibleReadMarker()
    if (!readMarkerFailed.value && visibleReadId > confirmedReadId) {
      void saveReadMarker()
    }
  }

  watch(isPageVisible, scheduleVisibleReadMarker, { flush: 'post' })

  onMounted(() => {
    document.addEventListener('visibilitychange', updatePageVisibility)
    window.addEventListener('scroll', scheduleVisibleReadMarker, { passive: true })
    window.addEventListener('resize', scheduleVisibleReadMarker)
  })

  onScopeDispose(() => {
    document.removeEventListener('visibilitychange', updatePageVisibility)
    window.removeEventListener('scroll', scheduleVisibleReadMarker)
    window.removeEventListener('resize', scheduleVisibleReadMarker)
    if (readFrame !== undefined) {
      window.cancelAnimationFrame(readFrame)
    }
    controller.abort()
  })

  return {
    readMarkerFailed: readonly(readMarkerFailed),
    scheduleVisibleReadMarker,
    saveReadMarker,
    resumeReadMarker,
  }
}
