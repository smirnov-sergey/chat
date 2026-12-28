import { afterEach, expect, test, vi } from 'vitest'
import { captureFirstScrollAnchor, captureScrollAnchor, captureScrollPosition, restoreScrollPosition } from './scrollPosition'

afterEach(() => vi.restoreAllMocks())

function createScroller(top = 100) {
  const container = document.createElement('div')
  const bounds = vi.spyOn(container, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, top, 200, 100))
  return { container, bounds }
}

function appendRow(container: HTMLElement, id: number, top: number, height = 20) {
  const row = document.createElement('div')
  row.setAttribute('data-message-id', String(id))
  container.append(row)
  const bounds = vi.spyOn(row, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, top, 200, height))
  return { row, bounds }
}

test('preserves the position of a surviving row across updates', () => {
  const { container } = createScroller()
  appendRow(container, 1, 50)
  const removed = appendRow(container, 2, 95)
  const anchor = appendRow(container, 3, 115)
  container.scrollTop = 80
  const restore = captureFirstScrollAnchor(container, 'data-message-id', (id) => id !== 2)

  removed.row.remove()
  anchor.bounds.mockReturnValue(new DOMRect(0, 140, 200, 20))
  expect(restore).toBeDefined()
  restore?.()
  expect(container.scrollTop).toBe(105)
})

test('keeps the first surviving row even when it starts below the viewport', () => {
  const { container } = createScroller()
  appendRow(container, 1, 60)
  const anchor = appendRow(container, 2, 220)
  container.scrollTop = 80
  const restore = captureFirstScrollAnchor(container, 'data-message-id')

  anchor.bounds.mockReturnValue(new DOMRect(0, 250, 200, 20))
  restore?.()
  expect(container.scrollTop).toBe(110)
})

test('uses the message content rather than its author label as the prepend anchor', () => {
  const { container } = createScroller()
  const { row, bounds } = appendRow(container, 1, 110)
  const content = document.createElement('p')
  row.append(content)
  const contentBounds = vi.spyOn(content, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 130, 200, 20))
  container.scrollTop = 80
  const restore = captureScrollAnchor(container, content)

  bounds.mockReturnValue(new DOMRect(0, 150, 200, 20))
  contentBounds.mockReturnValue(new DOMRect(0, 160, 200, 20))
  restore?.()
  expect(container.scrollTop).toBe(110)
})

test('ignores a detached anchor or a missing candidate', () => {
  const { container } = createScroller()
  const { row, bounds } = appendRow(container, 1, 120)
  container.scrollTop = 80
  const restore = captureScrollAnchor(container, row)
  expect(captureScrollAnchor(container, null)).toBeUndefined()
  expect(captureFirstScrollAnchor(container, 'data-message-id', () => false)).toBeUndefined()

  row.remove()
  bounds.mockReturnValue(new DOMRect(0, 0, 0, 0))
  restore?.()
  expect(container.scrollTop).toBe(80)
})

test('restores a saved position relative to the same message in a recreated view', () => {
  const { container } = createScroller()
  appendRow(container, 1, 60)
  appendRow(container, 2, 90, 0)
  appendRow(container, 3, 95, 20)
  appendRow(container, 4, 150)
  container.scrollTop = 80

  const position = captureScrollPosition(container, 'data-message-id')
  expect(position).toEqual({ top: 80, anchorId: '3', anchorOffset: -5 })

  const recreated = createScroller(120).container
  appendRow(recreated, 3, 145)
  restoreScrollPosition(recreated, 'data-message-id', position)
  expect(recreated.scrollTop).toBe(110)
})

test('falls back to the saved scroll offset when no visible or matching row exists', () => {
  const { container } = createScroller()
  appendRow(container, 1, 60)
  appendRow(container, 2, 200)
  container.scrollTop = 80
  const position = captureScrollPosition(container, 'data-message-id')
  expect(position).toEqual({ top: 80, anchorId: undefined, anchorOffset: undefined })

  container.scrollTop = 0
  restoreScrollPosition(container, 'data-message-id', position)
  expect(container.scrollTop).toBe(80)

  restoreScrollPosition(container, 'data-message-id', { top: 40, anchorId: '3', anchorOffset: 0 })
  expect(container.scrollTop).toBe(40)
})
