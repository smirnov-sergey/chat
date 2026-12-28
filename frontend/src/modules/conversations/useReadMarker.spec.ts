import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, expect, test, vi } from 'vitest'
import type { advanceConversationReadMarker } from './messagesApi'
import { useReadMarker } from './useReadMarker'

enableAutoUnmount(afterEach)
afterEach(() => vi.restoreAllMocks())

function mountReadMarker(ids: number[], pageVisibility: DocumentVisibilityState = 'visible') {
  const historyBody = ref<HTMLElement | null>(null)
  const isVisible = ref(true)
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(pageVisibility)
  const advance = vi.fn<typeof advanceConversationReadMarker>().mockResolvedValue('saved')
  const onSessionExpired = vi.fn()
  const positions = new Map<number, DOMRect>()
  let frame: FrameRequestCallback | undefined
  const requestFrame = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
    frame = callback
    return 42
  })
  const cancelFrame = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => { frame = undefined })
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const id = this.dataset.readableMessageId
    return id === undefined ? new DOMRect(0, 0, 100, 100) : positions.get(Number(id)) ?? new DOMRect(0, 100, 100, 20)
  })

  let marker!: ReturnType<typeof useReadMarker>
  const wrapper = mount(defineComponent({
    setup() {
      marker = useReadMarker({ conversationId: 8, historyBody, isVisible: () => isVisible.value, onSessionExpired }, advance)
      return () => h('div', { ref: historyBody }, [
        h('div', { 'data-message-id': 100 }, 'Нечитаемая запись'),
        ...ids.map((id) => h('div', { 'data-readable-message-id': id })),
      ])
    },
  }))

  function setPosition(id: number, top: number, height = 20) {
    positions.set(id, new DOMRect(0, top, 100, height))
  }

  function flushFrame() {
    const callback = frame
    frame = undefined
    callback?.(0)
  }

  return { wrapper, marker, advance, isVisible, visibility, setPosition, flushFrame, requestFrame, cancelFrame, onSessionExpired }
}

test('marks the newest partly visible incoming message and skips hidden or zero-height messages', async () => {
  const { marker, advance, setPosition, flushFrame, requestFrame } = mountReadMarker([10, 11, 12, 13, 14])
  setPosition(10, -30, 20)
  setPosition(11, -5, 10)
  setPosition(12, 20, 0)
  setPosition(13, 90, 20)
  setPosition(14, 100, 20)
  marker.scheduleVisibleReadMarker()
  marker.scheduleVisibleReadMarker()
  expect(requestFrame).toHaveBeenCalledOnce()
  flushFrame()
  await flushPromises()
  expect(advance).toHaveBeenCalledExactlyOnceWith(8, 13, expect.any(AbortSignal))

  marker.scheduleVisibleReadMarker()
  flushFrame()
  await flushPromises()
  expect(advance).toHaveBeenCalledOnce()

  setPosition(14, 95)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  await flushPromises()
  expect(advance).toHaveBeenCalledTimes(2)
  expect(advance).toHaveBeenLastCalledWith(8, 14, expect.any(AbortSignal))
})

test('coalesces advances while a read marker request is pending', async () => {
  const { marker, advance, setPosition, flushFrame } = mountReadMarker([11, 12, 13])
  let confirm!: (result: 'saved') => void
  advance.mockReturnValueOnce(new Promise((resolve) => { confirm = resolve }))
  setPosition(11, 0)
  marker.scheduleVisibleReadMarker()
  flushFrame()

  setPosition(12, 20)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  setPosition(13, 40)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  expect(advance).toHaveBeenCalledExactlyOnceWith(8, 11, expect.any(AbortSignal))

  confirm('saved')
  await flushPromises()
  expect(advance).toHaveBeenCalledTimes(2)
  expect(advance).toHaveBeenLastCalledWith(8, 13, expect.any(AbortSignal))
})

test('waits for visibility of both the page and the history pane', async () => {
  const { marker, advance, isVisible, visibility, setPosition, flushFrame, requestFrame } = mountReadMarker([11], 'hidden')
  setPosition(11, 0)
  isVisible.value = false
  marker.scheduleVisibleReadMarker()
  expect(requestFrame).not.toHaveBeenCalled()

  visibility.mockReturnValue('visible')
  document.dispatchEvent(new Event('visibilitychange'))
  await nextTick()
  expect(requestFrame).not.toHaveBeenCalled()

  isVisible.value = true
  marker.resumeReadMarker()
  flushFrame()
  await flushPromises()
  expect(advance).toHaveBeenCalledExactlyOnceWith(8, 11, expect.any(AbortSignal))
})

test('keeps an unsuccessful marker for explicit retry', async () => {
  const { marker, advance, setPosition, flushFrame } = mountReadMarker([11])
  advance.mockRejectedValueOnce(new Error('Network failed'))
  setPosition(11, 0)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  await flushPromises()
  expect(marker.readMarkerFailed.value).toBe(true)

  marker.resumeReadMarker()
  flushFrame()
  await flushPromises()
  expect(advance).toHaveBeenCalledOnce()
  await marker.saveReadMarker()
  expect(advance).toHaveBeenCalledTimes(2)
  expect(advance.mock.calls[1]).toEqual(advance.mock.calls[0])
  expect(marker.readMarkerFailed.value).toBe(false)
})

test('reports an expired session from the read marker endpoint', async () => {
  const { marker, advance, onSessionExpired, setPosition, flushFrame } = mountReadMarker([11])
  advance.mockResolvedValueOnce('session-expired')
  setPosition(11, 0)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  await flushPromises()
  expect(onSessionExpired).toHaveBeenCalledOnce()
  expect(marker.readMarkerFailed.value).toBe(false)
})

test('cancels a scheduled frame and an outstanding read marker on unmount', async () => {
  const { wrapper, marker, advance, setPosition, flushFrame, requestFrame, cancelFrame, onSessionExpired } = mountReadMarker([11])
  let confirm!: (result: 'session-expired') => void
  advance.mockReturnValueOnce(new Promise((resolve) => { confirm = resolve }))
  setPosition(11, 0)
  marker.scheduleVisibleReadMarker()
  flushFrame()
  marker.scheduleVisibleReadMarker()
  expect(requestFrame).toHaveBeenCalledTimes(2)
  const signal = advance.mock.calls[0][2]

  wrapper.unmount()
  expect(signal.aborted).toBe(true)
  expect(cancelFrame).toHaveBeenCalledWith(42)
  window.dispatchEvent(new Event('scroll'))
  window.dispatchEvent(new Event('resize'))
  expect(requestFrame).toHaveBeenCalledTimes(2)
  confirm('session-expired')
  await flushPromises()
  expect(onSessionExpired).not.toHaveBeenCalled()
  expect(advance).toHaveBeenCalledOnce()
})
