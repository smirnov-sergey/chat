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

  await wrapper.get('#notification-list > button').trigger('click')
  await flushPromises()

  const query = new URL(fetchMock.mock.calls[1][0].url).searchParams
  expect(query.get('before_id')).toBe(String(cursor.id))
  expect(query.get('before_created_at')).toBe(cursor.created_at)
  const items = wrapper.findAll('li')
  expect(items).toHaveLength(3)
  expect(items[0].text()).toContain('Приглашение в группу')
  expect(items[1].text()).toContain('Вам передали владение группой')
  expect(items[2].text()).toContain('Вас упомянули в сообщении')
  expect(wrapper.find('#notification-list > button').exists()).toBe(false)
})

test('retains the first page and retries its cursor after a failed request for more', async () => {
  const fetchMock = stubFetch(
    Response.json({ notifications: [invitation, transfer], next_cursor: cursor }),
    new Response(null, { status: 503 }),
    Response.json({ notifications: [mention], next_cursor: null }),
  )
  const wrapper = mount(NotificationList)
  await flushPromises()
  await wrapper.get('#notification-list > button').trigger('click')
  await flushPromises()

  expect(wrapper.findAll('li')).toHaveLength(2)
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить уведомления.')
  const retry = wrapper.get('#notification-list > button')
  expect(retry.text()).toBe('Повторить')
  await retry.trigger('click')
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

test('marks only the chosen notification after confirmation and preserves a newly loaded page', async () => {
  let finishMark: ((response: Response) => void) | undefined
  const pendingMark = new Promise<Response>((resolve) => {
    finishMark = resolve
  })
  const alreadyRead = { ...transfer, read_at: transfer.created_at }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ notifications: [invitation, alreadyRead], next_cursor: cursor }))
    .mockReturnValueOnce(pendingMark)
    .mockResolvedValueOnce(Response.json({ notifications: [mention], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(NotificationList)
  await flushPromises()

  const [unread, read] = wrapper.findAll('li')
  expect(unread.classes()).toContain('notification-unread')
  expect(unread.get('.notification-state').text()).toBe('Непрочитано')
  expect(read.classes()).not.toContain('notification-unread')
  expect(read.get('.notification-state').text()).toBe('Прочитано')
  expect(read.find('button').exists()).toBe(false)
  const mark = unread.get('button')
  await mark.trigger('click')
  await mark.trigger('click')
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(mark.attributes('disabled')).toBeDefined()
  expect(unread.get('.notification-state').text()).toBe('Непрочитано')

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('PUT')
  expect(new URL(request.url).pathname).toBe('/api/notifications/8/read')
  expect(request.body).toBeNull()
  await wrapper.get('#notification-list > button').trigger('click')
  await flushPromises()

  finishMark?.(new Response(null, { status: 204 }))
  await flushPromises()

  expect(unread.get('.notification-state').text()).toBe('Прочитано')
  expect(unread.classes()).not.toContain('notification-unread')
  expect(unread.find('button').exists()).toBe(false)
  expect(wrapper.findAll('li')).toHaveLength(3)
  expect(wrapper.findAll('li')[2].get('button').text()).toBe('Отметить прочитанным')
})

test('allows retrying a failed read mark', async () => {
  const fetchMock = stubFetch(
    Response.json({ notifications: [invitation], next_cursor: null }),
    new Response(null, { status: 503 }),
    new Response(null, { status: 204 }),
  )
  const wrapper = mount(NotificationList)
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()

  expect(wrapper.get('li [role="alert"]').text()).toContain('Не удалось отметить уведомление прочитанным.')
  expect(wrapper.get('li button').attributes('disabled')).toBeUndefined()
  await wrapper.get('li button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls[2][0].url).toBe(fetchMock.mock.calls[1][0].url)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('li').text()).toContain('Прочитано')
})

test('reports an expired session when marking a notification returns 401', async () => {
  stubFetch(
    Response.json({ notifications: [invitation], next_cursor: null }),
    new Response(null, { status: 401 }),
  )
  const wrapper = mount(NotificationList)
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
  expect(wrapper.get('li button').text()).toBe('Отметить прочитанным')
})
