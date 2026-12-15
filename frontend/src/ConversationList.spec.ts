import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationList from './ConversationList.vue'
import type { ConversationSummary } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

test('shows conversation titles in the order received from the server', async () => {
  const conversations = [
    {
      id: 7,
      type: 'group',
      title: 'Команда',
      created_at: '2026-12-15T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
    {
      id: 8,
      type: 'direct',
      title: 'Алиса',
      created_at: '2026-12-14T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
    {
      id: 6,
      type: 'personal',
      title: 'Избранное',
      created_at: '2026-12-13T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
  ] satisfies ConversationSummary[]
  const fetchMock = vi.fn().mockResolvedValue(Response.json(conversations))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mount(ConversationList)
  expect(wrapper.get('[role="status"]').text()).toBe('Загружаем переписки…')
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/conversations` }),
  )
  await flushPromises()

  expect(wrapper.findAll('li').map((item) => item.text())).toEqual(['Команда', 'Алиса', 'Избранное'])
})

test('shows an empty state when the account has no conversations', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([])))
  const wrapper = mount(ConversationList)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})

test('allows retrying a failed request', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ConversationList)
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить переписки.')
  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})
