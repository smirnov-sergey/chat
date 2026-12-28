import { apiClient } from '../../shared/api/client'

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

export async function uploadUserPhoto(
  userId: number,
  photo: File,
  signal: AbortSignal,
): Promise<'saved' | 'session-expired' | 'invalid-photo' | 'too-large'> {
  const { response } = await apiClient.PUT('/users/{id}/photo', {
    params: { path: { id: userId } },
    headers: { 'Content-Type': photo.type },
    // The generated type for format: binary is string. The serializer passes the File through.
    body: photo as unknown as string,
    bodySerializer: (body) => body,
    signal,
  })

  switch (response.status) {
    case 204:
      return 'saved'
    case 400:
    case 415:
      return 'invalid-photo'
    case 401:
      return 'session-expired'
    case 413:
      return 'too-large'
    default:
      throw new Error(`Profile photo upload failed with HTTP ${response.status}`)
  }
}

export async function deleteUserPhoto(
  userId: number,
  signal: AbortSignal,
): Promise<'deleted' | 'session-expired'> {
  const { response } = await apiClient.DELETE('/users/{id}/photo', {
    params: { path: { id: userId } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status !== 204) {
    throw new Error(`Profile photo deletion failed with HTTP ${response.status}`)
  }

  return 'deleted'
}
