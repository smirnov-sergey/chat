import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import UserAutocomplete from './UserAutocomplete.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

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
  }
  await wrapper.setProps({ disabled: true, modelValue: 'alex' })

  expect(input.attributes('disabled')).toBeDefined()
  expect(fetchMock).not.toHaveBeenCalled()
  expect(wrapper.find('.user-search-panel').exists()).toBe(false)
})
