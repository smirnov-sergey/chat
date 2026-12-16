import { apiClient } from './client'

export async function getUserPhoto(
  userId: number,
  signal: AbortSignal,
): Promise<Blob | 'session-expired' | 'missing'> {
  const { data, response } = await apiClient.GET('/users/{id}/photo', {
    params: { path: { id: userId } },
    parseAs: 'blob',
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 404) {
    return 'missing'
  }
  if (response.status !== 200 || data?.type !== 'image/png' || data.size === 0) {
    throw new Error(`Unexpected profile photo response (HTTP ${response.status})`)
  }

  return data
}
