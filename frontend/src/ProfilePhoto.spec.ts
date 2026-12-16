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
  expect(wrapper.text()).toBe('Фото профиля не загружено.')
})
