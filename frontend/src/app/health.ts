import { apiClient } from '../shared/api/client'

export async function getHealth(): Promise<'ok'> {
  const { data, response } = await apiClient.GET('/health')
  if (!response.ok) {
    throw new Error(`Health request failed with HTTP ${response.status}`)
  }

  if (data?.status !== 'ok') {
    throw new Error('Unexpected health response')
  }

  return data.status
}
