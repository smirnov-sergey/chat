import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

test('shows the Chat heading and reports the server status after loading', async () => {
  const fetchMock = vi.fn().mockResolvedValue(Response.json({ status: 'ok' }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mount(App)

  expect(wrapper.get('main h1').text()).toBe('Chat')
  expect(wrapper.get('[role="status"]').text()).toBe('Проверяем ответ сервера…')
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith('/api/health')

  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('Сервер отвечает: ok')
})

test.each([
  { reason: 'returns an HTTP error', response: new Response(null, { status: 503 }) },
  { reason: 'returns an unexpected status', response: Response.json({ status: 'unknown' }) },
])('shows an error when the server $reason', async ({ response }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response))

  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('Не удалось получить статус сервера')
})
