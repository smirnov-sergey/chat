export function openEventStream(path: string): EventSource | null {
  return typeof EventSource === 'undefined' ? null : new EventSource(path)
}
