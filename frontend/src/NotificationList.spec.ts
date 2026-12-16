import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import NotificationList from './NotificationList.vue'
import type { Notification } from './api/notifications'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const invitation = {
  id: 8,
  conversation_id: 3,
  conversation_message_id: null,
  kind: 'group_invitation',
  read_at: null,
  created_at: '2026-12-15T10:00:00.123456Z',
} satisfies Notification
const transfer = { ...invitation, id: 7, kind: 'group_transfer_ownership' } satisfies Notification
const mention = { ...invitation, id: 6, kind: 'user_mention', conversation_message_id: 5 } satisfies Notification
const cursor = { id: transfer.id, created_at: transfer.created_at }

function stubFetch(...responses: Response[]) {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  for (const response of responses) {
    fetchMock.mockResolvedValueOnce(response)
  }
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

test('shows notification types and appends the next page using both cursor fields', async () => {
  const fetchMock = stubFetch(
    Response.json({ notifications: [invitation, transfer], next_cursor: cursor }),
    Response.json({ notifications: [mention], next_cursor: null }),
  )
  const wrapper = mount(NotificationList)
  await flushPromises()

  const first = fetchMock.mock.calls[0][0]
  expect(first.method).toBe('GET')
  expect(new URL(first.url).pathname).toBe('/api/notifications')
  expect(new URL(first.url).search).toBe('')
  expect(wrapper.findAll('li')).toHaveLength(2)
  expect(wrapper.get('time').attributes('datetime')).toBe(invitation.created_at)

  await wrapper.get('button').trigger('click')
  await flushPromises()

  const query = new URL(fetchMock.mock.calls[1][0].url).searchParams
  expect(query.get('before_id')).toBe(String(cursor.id))
  expect(query.get('before_created_at')).toBe(cursor.created_at)
  const items = wrapper.findAll('li')
  expect(items).toHaveLength(3)
  expect(items[0].text()).toContain('Приглашение в группу')
  expect(items[1].text()).toContain('Вам передали владение группой')
  expect(items[2].text()).toContain('Вас упомянули в сообщении')
  expect(wrapper.find('button').exists()).toBe(false)
})

test('retains the first page and retries its cursor after a failed request for more', async () => {
  const fetchMock = stubFetch(
    Response.json({ notifications: [invitation, transfer], next_cursor: cursor }),
    new Response(null, { status: 503 }),
    Response.json({ notifications: [mention], next_cursor: null }),
  )
  const wrapper = mount(NotificationList)
  await flushPromises()
  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(wrapper.findAll('li')).toHaveLength(2)
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить уведомления.')
  expect(wrapper.get('button').text()).toBe('Повторить')
  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls[2][0].url).toBe(fetchMock.mock.calls[1][0].url)
  expect(wrapper.findAll('li')).toHaveLength(3)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('shows the empty list', async () => {
  stubFetch(Response.json({ notifications: [], next_cursor: null }))
  const wrapper = mount(NotificationList)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет уведомлений.')
})
