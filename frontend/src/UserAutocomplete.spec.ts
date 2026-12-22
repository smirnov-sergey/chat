import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import UserAutocomplete from './UserAutocomplete.vue'

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function mountAutocomplete() {
  return mount(UserAutocomplete, {
    props: { id: 'recipient-username', label: 'Имя пользователя собеседника', modelValue: '' },
  })
}

test('displays the labeled field and searches a valid normalized prefix', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json([
      { id: 8, username: 'alex', name: 'Алексей' },
      { id: 9, username: 'alex_1', name: 'Александр' },
    ]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')

  expect(wrapper.get('label').attributes('for')).toBe('recipient-username')
  expect(input.attributes('id')).toBe('recipient-username')
  expect(input.attributes('aria-expanded')).toBe('false')
  expect(wrapper.find('[role="listbox"]').exists()).toBe(false)

  await input.trigger('focus')
  await input.setValue('al')
  expect(fetchMock).not.toHaveBeenCalled()
  await input.setValue(' AlEx ')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([' AlEx '])
  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(new URL(fetchMock.mock.calls[0][0].url).searchParams.get('q')).toBe('alex')
  expect(input.attributes('aria-expanded')).toBe('true')
  expect(input.attributes('aria-controls')).toBe('recipient-username-results')
  expect(wrapper.get('[role="listbox"]').attributes('id')).toBe('recipient-username-results')
  expect(wrapper.findAll('[role="option"]').map((item) => item.get('.user-search-name').text()))
    .toEqual(['Алексей', 'Александр'])
  expect(wrapper.findAll('[role="option"]').map((item) => item.get('.user-search-username').text()))
    .toEqual(['alex', 'alex_1'])
})

test('shows an empty result and closes the panel when the field loses focus', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(Response.json([])))
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('Пользователи не найдены.')
  expect(input.attributes('aria-expanded')).toBe('false')
  await input.trigger('blur')
  expect(wrapper.find('.user-search-panel').exists()).toBe(false)
})

test('does not search invalid or disabled input', async () => {
  const fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  for (const value of ['ab', 'алекс', 'alex%', 'alex\0', 'a'.repeat(33)]) {
    await input.setValue(value)
    await vi.advanceTimersByTimeAsync(300)
  }
  await wrapper.setProps({ disabled: true, modelValue: 'alex' })
  await vi.advanceTimersByTimeAsync(300)

  expect(input.attributes('disabled')).toBeDefined()
  expect(fetchMock).not.toHaveBeenCalled()
  expect(wrapper.find('.user-search-panel').exists()).toBe(false)
})

test('waits 300 ms after the last change of the search prefix', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')

  await input.trigger('focus')
  await input.setValue('ale')
  await vi.advanceTimersByTimeAsync(299)
  expect(fetchMock).not.toHaveBeenCalled()
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(299)
  expect(fetchMock).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(new URL(fetchMock.mock.calls[0][0].url).searchParams.get('q')).toBe('alex')
})

test.each(['blur', 'disabled', 'invalid prefix', 'unmount'] as const)('cancels the scheduled search on %s', async (action) => {
  const fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(100)

  if (action === 'blur') {
    await input.trigger('blur')
  } else if (action === 'disabled') {
    await wrapper.setProps({ disabled: true })
  } else if (action === 'invalid prefix') {
    await input.setValue('al')
  } else {
    wrapper.unmount()
  }
  await vi.advanceTimersByTimeAsync(300)
  expect(fetchMock).not.toHaveBeenCalled()
})

test('ignores a stale response after changing the query', async () => {
  let finishRequest!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishRequest = resolve }))
    .mockResolvedValueOnce(Response.json([{ id: 8, username: 'anna', name: 'Анна' }]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')

  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  expect(wrapper.get('[role="status"]').text()).toBe('Ищем пользователей…')
  await input.setValue('anna')
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
  expect(wrapper.find('.user-search-panel').exists()).toBe(false)
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  finishRequest(Response.json([{ id: 9, username: 'alex', name: 'Алексей' }]))
  await flushPromises()
  expect(wrapper.get('[role="option"]').text()).toContain('anna')
  expect(wrapper.text()).not.toContain('Алексей')
})

test.each(['blur', 'disabled', 'unmount'] as const)('aborts an active search on %s', async (action) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockReturnValueOnce(new Promise<Response>(() => {}))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  expect(fetchMock).toHaveBeenCalledTimes(1)

  if (action === 'blur') {
    await input.trigger('blur')
  } else if (action === 'disabled') {
    await wrapper.setProps({ disabled: true })
  } else {
    wrapper.unmount()
  }
  expect(fetchMock.mock.calls[0][0].signal.aborted).toBe(true)
})

test.each([
  { status: 400, message: 'Проверьте имя пользователя.' },
  { status: 500, message: 'Не удалось найти пользователей.' },
])('displays the error for HTTP $status and permits another search', async ({ status, message }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe(message)

  await input.setValue('anna')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('[role="status"]').text()).toBe('Пользователи не найдены.')
})

test('emits session-expired and closes the panel on HTTP 401', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 })))
  const wrapper = mountAutocomplete()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
  expect(wrapper.find('.user-search-panel').exists()).toBe(false)
})
