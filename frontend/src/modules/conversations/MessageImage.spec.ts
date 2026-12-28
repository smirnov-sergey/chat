import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import MessageImage from './MessageImage.vue'
import type { ConversationMessageFile } from '../../api/conversations'

enableAutoUnmount(afterEach)

const file: ConversationMessageFile = {
  id: 11,
  filename: 'Фото.png',
  size: 128,
  mime_type: 'image/png',
  metadata: { image_width: 256, image_height: 128 },
}
const fileUrl = '/api/conversations/7/messages/50/files/11'

test.each([
  file,
  { ...file, filename: 'photo.jpg', mime_type: 'image/jpeg' },
])('displays and provides download for $filename', async (imageFile) => {
  const wrapper = mount(MessageImage, { props: { conversationId: 7, messageId: 50, file: imageFile } })
  const preview = wrapper.get('.message-image-preview')
  const image = wrapper.get('img')
  const download = wrapper.get('.message-image-download')

  expect(image.attributes('src')).toBe(fileUrl)
  expect(image.attributes('alt')).toBe(imageFile.filename)
  expect(image.attributes('loading')).toBe('lazy')
  expect(image.attributes('decoding')).toBe('async')
  expect(image.attributes('width')).toBe('256')
  expect(image.attributes('height')).toBe('128')
  expect(preview.attributes('href')).toBe(fileUrl)
  expect(preview.attributes('target')).toBe('_blank')
  expect(preview.attributes('rel')).toBe('noopener noreferrer')
  expect(preview.attributes('aria-busy')).toBe('true')
  expect(download.attributes('href')).toBe(fileUrl)
  expect(download.attributes('download')).toBe(imageFile.filename)
  expect(wrapper.get('[role="status"]').text()).toBe('Загрузка…')

  await image.trigger('load')
  expect(preview.attributes('aria-busy')).toBe('false')
  expect(wrapper.find('[role="status"]').exists()).toBe(false)
})

test.each([
  { width: 4096, height: 2048, displayWidth: 320, displayHeight: 160 },
  { width: 600, height: 1200, displayWidth: 160, displayHeight: 320 },
  { width: 32, height: 16, displayWidth: 32, displayHeight: 16 },
])('reserves a bounded aspect ratio for $width × $height', ({ width, height, displayWidth, displayHeight }) => {
  const wrapper = mount(MessageImage, {
    props: { conversationId: 7, messageId: 50, file: { ...file, metadata: { image_width: width, image_height: height } } },
  })

  expect(wrapper.get('img').attributes('width')).toBe(String(displayWidth))
  expect(wrapper.get('img').attributes('height')).toBe(String(displayHeight))
})

test('displays an image without explicit dimensions when metadata is missing', () => {
  const wrapper = mount(MessageImage, { props: { conversationId: 7, messageId: 50, file: { ...file, metadata: {} } } })
  const image = wrapper.get('img')
  expect(image.attributes('width')).toBeUndefined()
  expect(image.attributes('height')).toBeUndefined()
  expect(image.attributes('src')).toBe(fileUrl)
})

test('shows an error and resets loading when the image changes', async () => {
  const wrapper = mount(MessageImage, { props: { conversationId: 7, messageId: 50, file } })
  await wrapper.get('img').trigger('error')
  expect(wrapper.find('img').exists()).toBe(false)
  expect(wrapper.get('[role="status"]').text()).toBe('Изображение недоступно.')
  expect(wrapper.get('.message-image-download').attributes('href')).toBe(fileUrl)

  await wrapper.setProps({ conversationId: 8, messageId: 51, file: { ...file, id: 12 } })
  expect(wrapper.get('img').attributes('src')).toBe('/api/conversations/8/messages/51/files/12')
  expect(wrapper.get('.message-image-download').attributes('href')).toBe('/api/conversations/8/messages/51/files/12')
  expect(wrapper.get('[role="status"]').text()).toBe('Загрузка…')
})

test('does not render a preview of an unsupported file format', () => {
  const wrapper = mount(MessageImage, {
    props: { conversationId: 7, messageId: 50, file: { ...file, mime_type: 'application/pdf', filename: 'report.pdf' } },
  })
  expect(wrapper.find('.message-image').exists()).toBe(false)
})
