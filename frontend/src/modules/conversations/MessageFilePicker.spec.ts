import { enableAutoUnmount, mount, type DOMWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import MessageFilePicker from './MessageFilePicker.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.restoreAllMocks())

const png = new File(['a'.repeat(2048)], 'Фото.png', { type: 'image/png' })
const jpeg = new File(['jpeg'], 'photo.JPG', { type: 'image/jpeg' })
const pdf = new File(['%PDF-1.4\n%%EOF\n'], 'Отчёт.pdf', { type: 'application/pdf' })
const docx = new File(['PK\x03\x04'], 'Договор.docx', { type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' })

async function selectFile(input: Pick<DOMWrapper<HTMLInputElement>, 'element' | 'trigger'>, file: File | null) {
  Object.defineProperty(input.element, 'files', { configurable: true, value: file === null ? [] : [file] })
  await input.trigger('change')
}

test('opens a file picker restricted to JPEG, PNG, PDF and DOCX', async () => {
  const wrapper = mount(MessageFilePicker, { props: { file: null } })
  const input = wrapper.get<HTMLInputElement>('input[type="file"]')
  const click = vi.spyOn(input.element, 'click').mockImplementation(() => {})

  expect(input.attributes('accept')).toBe('.jpg,.jpeg,.png,.pdf,.docx')
  await wrapper.get('button').trigger('click')
  expect(click).toHaveBeenCalledOnce()
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)
})

test.each([png, jpeg, pdf, docx, new File(['png'], 'valid.PNG'), new File(['%PDF-1.4'], 'valid.PDF'), new File(['PK\x03\x04'], 'valid.DOCX')])('allows selecting $name', async (file) => {
  const wrapper = mount(MessageFilePicker, { props: { file: null } })
  const input = wrapper.get<HTMLInputElement>('input[type="file"]')
  await selectFile(input, file)

  expect(wrapper.emitted('update:file')).toEqual([[file]])
  expect(input.element.value).toBe('')
})

test('displays the selection and releases preview URLs on replacement, removal and unmount', async () => {
  const create = vi.spyOn(URL, 'createObjectURL')
    .mockReturnValueOnce('blob:first')
    .mockReturnValueOnce('blob:second')
    .mockReturnValueOnce('blob:third')
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const wrapper = mount(MessageFilePicker, { props: { file: png } })

  expect(create).toHaveBeenCalledWith(png)
  expect(wrapper.get('img').attributes('src')).toBe('blob:first')
  expect(wrapper.get('.message-file-name').text()).toBe(png.name)
  expect(wrapper.get('.message-file-size').text()).toBe('2 КиБ')

  await wrapper.setProps({ file: jpeg })
  expect(revoke).toHaveBeenCalledWith('blob:first')
  expect(create).toHaveBeenLastCalledWith(jpeg)
  expect(wrapper.get('img').attributes('src')).toBe('blob:second')
  expect(wrapper.get('.message-file-size').text()).toBe('4 Б')

  await wrapper.get('[aria-label="Убрать файл"]').trigger('click')
  expect(wrapper.emitted('update:file')).toEqual([[null]])
  await wrapper.setProps({ file: null })
  expect(revoke).toHaveBeenCalledWith('blob:second')
  expect(wrapper.find('.message-file-selection').exists()).toBe(false)

  await wrapper.setProps({ file: png })
  wrapper.unmount()
  expect(revoke.mock.calls).toEqual([['blob:first'], ['blob:second'], ['blob:third']])
})

test.each([pdf, docx])('displays $name metadata and releases image previews when selecting a document', async (file) => {
  const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:photo')
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const wrapper = mount(MessageFilePicker, { props: { file } })

  expect(wrapper.get('.message-file-name').text()).toBe(file.name)
  expect(wrapper.get('.message-file-size').text()).toBe(`${file.size} Б`)
  expect(wrapper.find('img').exists()).toBe(false)
  expect(create).not.toHaveBeenCalled()

  await wrapper.setProps({ file: png })
  expect(wrapper.get('img').attributes('src')).toBe('blob:photo')
  expect(create).toHaveBeenCalledOnce()

  await wrapper.setProps({ file })
  expect(revoke).toHaveBeenCalledWith('blob:photo')
  expect(create).toHaveBeenCalledOnce()
  expect(wrapper.find('img').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('Предпросмотр недоступен.')
  await wrapper.get('[aria-label="Убрать файл"]').trigger('click')
  expect(wrapper.emitted('update:file')).toEqual([[null]])
})

test.each([
  new File([], 'empty.png', { type: 'image/png' }),
  new File([], 'empty.pdf', { type: 'application/pdf' }),
  new File([], 'empty.docx', { type: docx.type }),
  new File(['PK\x03\x04'], 'document.docm'),
  new File(['text'], 'note.txt', { type: 'text/plain' }),
])('rejects $name without replacing the selected image', async (file) => {
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:photo')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const wrapper = mount(MessageFilePicker, { props: { file: png } })
  const input = wrapper.get<HTMLInputElement>('input[type="file"]')
  await selectFile(input, file)

  expect(wrapper.get('[role="alert"]').text()).toBe('Выберите непустой файл JPEG, PNG, PDF или DOCX.')
  expect(wrapper.get('.message-file-name').text()).toBe(png.name)
  expect(wrapper.emitted('update:file')).toBeUndefined()

  await selectFile(input, jpeg)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.emitted('update:file')).toEqual([[jpeg]])
})

test('retains the selection when the picker is cancelled or the preview fails', async () => {
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:photo')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const wrapper = mount(MessageFilePicker, { props: { file: png } })
  await selectFile(wrapper.get<HTMLInputElement>('input[type="file"]'), null)
  expect(wrapper.emitted('update:file')).toBeUndefined()

  await wrapper.get('img').trigger('error')
  expect(wrapper.find('img').exists()).toBe(false)
  expect(wrapper.text()).toContain('Предпросмотр недоступен.')
  expect(wrapper.get('.message-file-name').text()).toBe(png.name)
  expect(wrapper.emitted('update:file')).toBeUndefined()
})

test.each([png, pdf, docx])('disables selection and removal of $name while sending', async (file) => {
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:photo')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const wrapper = mount(MessageFilePicker, { props: { file, disabled: true } })
  const input = wrapper.get<HTMLInputElement>('input[type="file"]')
  expect(input.attributes('disabled')).toBeDefined()
  expect(wrapper.findAll('button').every((button) => button.attributes('disabled') !== undefined)).toBe(true)
  await selectFile(input, jpeg)
  await wrapper.get('[aria-label="Убрать файл"]').trigger('click')
  expect(wrapper.emitted('update:file')).toBeUndefined()
})
