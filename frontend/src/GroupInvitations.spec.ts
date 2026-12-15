import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import GroupInvitations from './GroupInvitations.vue'
import type { GroupInvitation } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

test('shows pending group invitations in the order received', async () => {
  const invitations = [
    { conversation_id: 3, group_name: 'Команда', created_at: '2026-12-15T10:00:00Z' },
    { conversation_id: 8, group_name: 'Коллеги', created_at: '2026-12-14T10:00:00Z' },
  ] satisfies GroupInvitation[]
  const fetchMock = vi.fn().mockResolvedValue(Response.json(invitations))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mount(GroupInvitations)
  expect(wrapper.get('[role="status"]').text()).toBe('Загружаем приглашения…')
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({
      method: 'GET',
      url: `${window.location.origin}/api/conversations/invitations`,
    }),
  )
  await flushPromises()

  expect(wrapper.findAll('li').map((item) => item.text())).toEqual(['Команда', 'Коллеги'])
})

test('shows an empty state when there are no pending invitations', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([])))
  const wrapper = mount(GroupInvitations)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('Нет входящих приглашений.')
})

test('allows retrying a failed invitation request', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(GroupInvitations)
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить приглашения.')
  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(wrapper.get('[role="status"]').text()).toBe('Нет входящих приглашений.')
})
