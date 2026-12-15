import { vi } from 'vitest'

export function stubEventSource() {
  const streams: FakeEventSource[] = []
  class FakeEventSource extends EventTarget {
    static readonly CLOSED = 2
    readyState = 0
    close = vi.fn(() => {
      this.readyState = FakeEventSource.CLOSED
    })

    constructor(readonly url: string) {
      super()
      streams.push(this)
    }
  }

  vi.stubGlobal('EventSource', FakeEventSource)
  return streams
}
