import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, expect, test } from 'vitest'
import MessageDeletionDialog from './MessageDeletionDialog.vue'
import { stubDialog } from '../../test/stubDialog'

enableAutoUnmount(afterEach)
let restoreDialog: () => void
beforeAll(() => { restoreDialog = stubDialog() })
afterAll(() => restoreDialog())

test.each(['direct', 'group'] as const)('offers both deletion scopes in a %s conversation', async (conversationType) => {
  const wrapper = mount(MessageDeletionDialog, { props: { conversationType } })
  const dialog = wrapper.get<HTMLDialogElement>('dialog')
  expect(dialog.element.open).toBe(true)
  expect(wrapper.get('h2').text()).toBe('Удалить сообщение?')
  expect(dialog.attributes('aria-labelledby')).toBe(wrapper.get('h2').attributes('id'))
  expect(wrapper.get<HTMLInputElement>('input[value="self"]').element.checked).toBe(true)
  expect(wrapper.emitted('confirm')).toBeUndefined()

  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([['self']])

  await wrapper.get('input[value="all"]').setValue(true)
  expect(wrapper.text()).toContain('Сообщение исчезнет у всех участников переписки без возможности восстановления.')
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([['self'], ['all']])
})

test('confirms deletion for all in saved messages without a scope choice', async () => {
  const wrapper = mount(MessageDeletionDialog, { props: { conversationType: 'personal' } })
  expect(wrapper.find('fieldset').exists()).toBe(false)
  expect(wrapper.text()).toContain('Сообщение будет удалено из «Избранного» без возможности восстановления.')
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([['all']])
})

test('cancels the dialog using the cancel button or Escape', async () => {
  const wrapper = mount(MessageDeletionDialog, { props: { conversationType: 'direct' } })
  expect(wrapper.get('button[autofocus]').text()).toBe('Отмена')
  await wrapper.get('button[type="button"]').trigger('click')
  await wrapper.get('dialog').trigger('cancel')
  expect(wrapper.emitted('cancel')).toEqual([[], []])
  expect(wrapper.emitted('confirm')).toBeUndefined()
})

test('blocks changing the scope, confirmation and cancellation during deletion', async () => {
  const wrapper = mount(MessageDeletionDialog, { props: { conversationType: 'group', pending: true } })
  expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="button"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="submit"]').text()).toBe('Удаляем…')
  await wrapper.get('form').trigger('submit')
  await wrapper.get('dialog').trigger('cancel')
  expect(wrapper.emitted('confirm')).toBeUndefined()
  expect(wrapper.emitted('cancel')).toBeUndefined()
})

test('keeps the selected scope and allows retrying after an error', async () => {
  const wrapper = mount(MessageDeletionDialog, { props: { conversationType: 'group' } })
  await wrapper.get('input[value="all"]').setValue(true)
  await wrapper.setProps({ pending: true })
  await wrapper.setProps({ pending: false, error: 'Не удалось удалить сообщение.' })

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось удалить сообщение.')
  expect(wrapper.get<HTMLInputElement>('input[value="all"]').element.checked).toBe(true)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([['all']])
})
