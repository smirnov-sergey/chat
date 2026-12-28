import { apiClient } from '../../shared/api/client'
import type { components } from '../../shared/api/schema'

export type Notification = components['schemas']['NotificationResponse']
export type NotificationPage = components['schemas']['NotificationPageResponse']
type NotificationCursor = NonNullable<NotificationPage['next_cursor']>

export async function listNotifications(
  signal: AbortSignal,
  cursor?: NotificationCursor,
): Promise<NotificationPage | null> {
  const { data, response } = await apiClient.GET('/notifications', {
    params: {
      query: cursor ? { before_id: cursor.id, before_created_at: cursor.created_at } : undefined,
    },
    signal,
  })

  if (response.status === 401) {
    return null
  }
  if (response.status !== 200 || !Array.isArray(data?.notifications)) {
    throw new Error(`Unexpected notification list response (HTTP ${response.status})`)
  }
  const next = data.next_cursor
  if (next !== null && (!Number.isInteger(next?.id) || next.id <= 0 ||
      typeof next.created_at !== 'string' || Number.isNaN(Date.parse(next.created_at)))) {
    throw new Error('Unexpected notification cursor')
  }

  return data
}

export async function markNotificationRead(
  notificationId: number,
  signal: AbortSignal,
): Promise<'saved' | 'session-expired'> {
  const { response } = await apiClient.PUT('/notifications/{id}/read', {
    params: { path: { id: notificationId } },
    signal,
  })

  if (response.status === 401) {
    return 'session-expired'
  }
  if (response.status !== 204) {
    throw new Error(`Marking the notification as read failed with HTTP ${response.status}`)
  }

  return 'saved'
}
