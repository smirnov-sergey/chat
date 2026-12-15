export async function getHealth(): Promise<'ok'> {
  const response = await fetch('/api/health')
  if (!response.ok) {
    throw new Error(`Health request failed with HTTP ${response.status}`)
  }

  const body: unknown = await response.json()
  if (typeof body !== 'object' || body === null || !('status' in body) || body.status !== 'ok') {
    throw new Error('Unexpected health response')
  }

  return body.status
}
