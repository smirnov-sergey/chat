import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, expect, test } from 'vitest'
import MessageEditingDialog from './MessageEditingDialog.vue'
import { stubDialog } from '../../test/stubDialog'

enableAutoUnmount(afterEach)
let restoreDialog: () => void
beforeAll(() => { restoreDialog = stubDialog() })
afterAll(() => restoreDialog())

const initialText = '  Привет!\nКак дела? '

test('opens with the current text and confirms edited text without trimming it', async () => {
  const wrapper = mount(MessageEditingDialog, { attachTo: document.body, props: { initialText } })
  const dialog = wrapper.get<HTMLDialogElement>('dialog')
  const field = wrapper.get<HTMLTextAreaElement>('textarea')
  const save = wrapper.get('button[type="submit"]')

  expect(dialog.element.open).toBe(true)
  expect(dialog.attributes('aria-labelledby')).toBe(wrapper.get('h2').attributes('id'))
  expect(wrapper.get('label').attributes('for')).toBe(field.attributes('id'))
  expect(field.attributes('aria-describedby')).toBe(wrapper.get('.field-hint').attributes('id'))
  expect(document.activeElement).toBe(field.element)
  expect(field.element.value).toBe(initialText)
  expect(save.attributes('disabled')).toBeDefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toBeUndefined()

  const editedText = '  Исправление 👋\nВторая строка  '
  await field.setValue(editedText)
  expect(save.attributes('disabled')).toBeUndefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([[editedText]])
  expect(wrapper.emitted('cancel')).toBeUndefined()

  wrapper.unmount()
  expect(dialog.element.open).toBe(false)
})

test.each([
  { name: 'empty text', text: '' },
  { name: 'whitespace only', text: ' \t\n' },
  { name: 'Unicode whitespace only', text: '\u0085' },
  { name: 'null character', text: 'text\0' },
  { name: 'over the character limit', text: 'я'.repeat(4001) },
])('rejects $name without confirming', async ({ text }) => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText } })
  const field = wrapper.get('textarea')
  await field.setValue(text)
  expect(field.attributes('aria-invalid')).toBe('true')
  const error = wrapper.get('[role="alert"]')
  expect(error.text()).toContain('Введите от 1 до 4000 символов.')
  expect(field.attributes('aria-describedby')?.split(' ')).toContain(error.attributes('id'))
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toBeUndefined()
})

test('counts Unicode code points and accepts a message at the limit', async () => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText } })
  const text = '👋'.repeat(4000)
  await wrapper.get('textarea').setValue(text)
  expect(wrapper.get('.field-hint').text()).toBe('4000 / 4000 символов')
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([[text]])
})

test.each([
  { initialText: '', caption: 'Новая подпись' },
  { initialText: 'Старая подпись', caption: 'Новая подпись' },
  { initialText: 'Старая подпись', caption: '' },
])('allows changing an image caption from "$initialText" to "$caption"', async ({ initialText, caption }) => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText, hasFile: true } })
  expect(wrapper.get('label').text()).toBe('Подпись (необязательно)')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  await wrapper.get('textarea').setValue(caption)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([[caption]])
})

test.each([' \t\n', '\u0085', 'text\0', 'я'.repeat(4001)])('rejects invalid image captions', async (caption) => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText, hasFile: true } })
  await wrapper.get('textarea').setValue(caption)
  expect(wrapper.get('textarea').attributes('aria-invalid')).toBe('true')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toBeUndefined()
})

test('cancels the dialog using the cancel button or Escape', async () => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText } })
  await wrapper.get('textarea').setValue('Несохранённое изменение')
  await wrapper.get('button[type="button"]').trigger('click')
  await wrapper.get('dialog').trigger('cancel')
  expect(wrapper.emitted('cancel')).toEqual([[], []])
  expect(wrapper.emitted('confirm')).toBeUndefined()
})

test('blocks input, confirmation and cancellation during editing', async () => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText } })
  await wrapper.get('textarea').setValue('Исправление')
  await wrapper.setProps({ pending: true })

  expect(wrapper.get('textarea').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="button"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="submit"]').text()).toBe('Сохраняем…')
  await wrapper.get('form').trigger('submit')
  await wrapper.get('dialog').trigger('cancel')
  await wrapper.get('button[type="button"]').trigger('click')
  expect(wrapper.emitted('confirm')).toBeUndefined()
  expect(wrapper.emitted('cancel')).toBeUndefined()
})

test('preserves the entered text and allows retrying after an error', async () => {
  const wrapper = mount(MessageEditingDialog, { props: { initialText } })
  const text = 'Исправление'
  await wrapper.get('textarea').setValue(text)
  await wrapper.get('form').trigger('submit')
  await wrapper.setProps({ pending: true })
  await wrapper.setProps({ pending: false, error: 'Не удалось сохранить сообщение.' })

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось сохранить сообщение.')
  expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe(text)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('form').trigger('submit')
  expect(wrapper.emitted('confirm')).toEqual([[text], [text]])
})
