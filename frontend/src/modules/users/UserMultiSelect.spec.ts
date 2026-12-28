import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import UserMultiSelect from './UserMultiSelect.vue'
import UserAutocomplete from './UserAutocomplete.vue'

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const users = [
  { id: 8, username: 'alex', name: 'Алексей' },
  { id: 9, username: 'alex_1', name: 'Александр' },
]

function mountMultiSelect(maxUsers = 49) {
  return mount(UserMultiSelect, {
    props: { id: 'group-invitees', label: 'Имена пользователей для приглашения', maxUsers, modelValue: [] },
  })
}

test('selects multiple users, excludes selected users, and permits removing and reselecting them', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockImplementation(() => Promise.resolve(Response.json(users)))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountMultiSelect(2)
  const input = wrapper.get('input')

  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  await wrapper.findAll('[role="option"]')[0].trigger('click')
  expect(input.element.value).toBe('')
  expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([[users[0]]])
  expect(wrapper.get('[aria-label="Выбранные пользователи"]').text()).toContain('alex')

  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(wrapper.findAll('[role="option"]')).toHaveLength(1)
  expect(wrapper.get('[role="option"]').text()).toContain('alex_1')
  await wrapper.get('[role="option"]').trigger('click')
  expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([users])
  expect(input.attributes('disabled')).toBeDefined()
  expect(wrapper.get('.field-hint').text()).toBe('Выбрано 2 из 2')

  await wrapper.get('[aria-label="Удалить alex"]').trigger('click')
  expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([[users[1]]])
  expect(input.attributes('disabled')).toBeUndefined()
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(wrapper.findAll('[role="option"]')).toHaveLength(1)
  await wrapper.get('[role="option"]').trigger('click')
  expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([[users[1], users[0]]])
})

test('ignores repeated selections and selections beyond the limit', async () => {
  const wrapper = mountMultiSelect(2)
  const autocomplete = wrapper.getComponent(UserAutocomplete)
  autocomplete.vm.$emit('select', users[0])
  await flushPromises()
  autocomplete.vm.$emit('select', users[0])
  autocomplete.vm.$emit('select', users[1])
  await flushPromises()
  autocomplete.vm.$emit('select', { id: 10, username: 'alex_2', name: 'Александра' })
  await flushPromises()

  expect(wrapper.emitted('update:modelValue')).toEqual([[[users[0]]], [users]])
  expect(wrapper.get('[aria-label="Выбранные пользователи"]').findAll('li')).toHaveLength(2)
})

test('prevents Enter from submitting the form while entering a search query', async () => {
  const wrapper = mountMultiSelect()
  const input = wrapper.get('input')
  await input.setValue('alex')
  const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
  input.element.dispatchEvent(enter)
  expect(enter.defaultPrevented).toBe(true)
  expect(wrapper.emitted('update:modelValue')).toBeUndefined()
})

test('forwards session expiration from autocomplete', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 })))
  const wrapper = mountMultiSelect()
  const input = wrapper.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})
