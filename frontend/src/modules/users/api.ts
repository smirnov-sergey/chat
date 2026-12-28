import { apiClient } from '../../shared/api/client'
import type { components } from '../../shared/api/schema'

export type UserSearchResult = components['schemas']['UserSearchResultResponse']

export async function searchUsers(
  query: string,
  signal: AbortSignal,
): Promise<UserSearchResult[] | 'session-expired' | 'invalid-query'> {
  const { data, response } = await apiClient.GET('/users/search', {
    params: { query: { q: query } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status === 400) {
    return 'invalid-query'
  }
  if (response.status !== 200) {
    throw new Error(`User search request failed with HTTP ${response.status}`)
  }
  if (!Array.isArray(data) || data.length > 10 || !data.every((user) =>
    user != null && Number.isInteger(user.id) && user.id > 0 &&
    typeof user.username === 'string' && typeof user.name === 'string',
  )) {
    throw new Error('Unexpected user search response')
  }

  return data
}
