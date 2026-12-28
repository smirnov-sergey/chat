export type ScrollPosition = {
  top: number
  anchorId?: string
  anchorOffset?: number
}

export function captureScrollAnchor(container: HTMLElement, anchor: Element | null | undefined) {
  if (!anchor) {
    return
  }
  const top = anchor.getBoundingClientRect().top

  return () => {
    if (container.contains(anchor)) {
      container.scrollTop += anchor.getBoundingClientRect().top - top
    }
  }
}

export function captureFirstScrollAnchor(container: HTMLElement, idAttribute: string, includeId?: (id: number) => boolean) {
  const top = container.getBoundingClientRect().top
  const anchor = Array.from(container.querySelectorAll<HTMLElement>(`[${idAttribute}]`)).find((element) =>
    (includeId?.(Number(element.getAttribute(idAttribute))) ?? true) && element.getBoundingClientRect().bottom > top)

  return captureScrollAnchor(container, anchor)
}

export function captureScrollPosition(container: HTMLElement, idAttribute: string): ScrollPosition {
  const bounds = container.getBoundingClientRect()
  const anchor = Array.from(container.querySelectorAll<HTMLElement>(`[${idAttribute}]`)).find((element) => {
    const rect = element.getBoundingClientRect()
    return rect.height > 0 && rect.bottom > bounds.top && rect.top < bounds.bottom
  })

  return {
    top: container.scrollTop,
    anchorId: anchor?.getAttribute(idAttribute) ?? undefined,
    anchorOffset: anchor ? anchor.getBoundingClientRect().top - bounds.top : undefined,
  }
}

export function restoreScrollPosition(container: HTMLElement, idAttribute: string, position: ScrollPosition) {
  container.scrollTop = position.top
  if (position.anchorId !== undefined && position.anchorOffset !== undefined) {
    const anchor = container.querySelector(`[${idAttribute}="${position.anchorId}"]`)
    if (anchor) {
      container.scrollTop += anchor.getBoundingClientRect().top - container.getBoundingClientRect().top - position.anchorOffset
    }
  }
}
