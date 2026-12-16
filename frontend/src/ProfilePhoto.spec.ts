import { File } from 'node:buffer'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ProfilePhoto from './ProfilePhoto.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

test('allows retrying a failed photo request', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ProfilePhoto, { props: { userId: 7 } })
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить фото профиля.')

  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls[1][0].url).toBe(fetchMock.mock.calls[0][0].url)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.text()).toContain('Фото профиля не загружено.')
})

const jpegBytes = new Uint8Array([0xff, 0xd8, 0xff, 0xd9])
const jpeg = new File([jpegBytes], 'photo.jpg', { type: 'image/jpeg' })

async function openUpload(file = jpeg) {
  const wrapper = mount(ProfilePhoto, { props: { userId: 7 } })
  await flushPromises()
  const input = wrapper.get('input[type="file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change')
  return wrapper
}

function pngPhoto() {
  return new Response(new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]), {
    headers: { 'Content-Type': 'image/png' },
  })
}

test('uploads raw photo bytes and replaces the displayed photo with the server PNG', async () => {
  const createObjectURL = vi.fn<(photo: Blob) => string>()
    .mockReturnValueOnce('blob:old-photo')
    .mockReturnValueOnce('blob:new-photo')
  const revokeObjectURL = vi.fn<(url: string) => void>()
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL = createObjectURL
    static revokeObjectURL = revokeObjectURL
  })
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(pngPhoto())
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(pngPhoto())
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = await openUpload()
  expect(wrapper.get('img').attributes('src')).toBe('blob:old-photo')

  await wrapper.get('form').trigger('submit')
  await flushPromises()

  const [initial, upload, refresh] = fetchMock.mock.calls.map(([request]) => request)
  expect(upload.method).toBe('PUT')
  expect(new URL(upload.url).pathname).toBe('/api/users/7/photo')
  expect(upload.headers.get('Content-Type')).toBe('image/jpeg')
  expect(new Uint8Array(await upload.arrayBuffer())).toEqual(jpegBytes)
  expect(refresh.method).toBe('GET')
  expect(refresh.url).toBe(initial.url)
  expect(revokeObjectURL).toHaveBeenCalledWith('blob:old-photo')
  expect(wrapper.get('img').attributes('src')).toBe('blob:new-photo')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
})

test('rejects unsupported files before uploading', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = await openUpload(new File(['text'], 'note.txt', { type: 'text/plain' }))
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(wrapper.get('form [role="alert"]').text()).toContain('Выберите файл JPEG или PNG.')
})

test.each([
  { status: 400, message: 'Выберите файл JPEG или PNG.' },
  { status: 413, message: 'Файл превышает допустимый размер.' },
  { status: 503, message: 'Не удалось подтвердить загрузку фото.' },
])('allows retrying photo upload after HTTP $status', async ({ status, message }) => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(new Response(null, { status }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = await openUpload()
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'PUT'])
  expect(wrapper.get('form [role="alert"]').text()).toContain(message)
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
})

test('reports an expired session when photo upload returns HTTP 401', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = await openUpload()
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
})
