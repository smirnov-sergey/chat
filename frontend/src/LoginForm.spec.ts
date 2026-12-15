import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import LoginForm from './LoginForm.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

async function submitLogin() {
  const wrapper = mount(LoginForm)
  await wrapper.get('input[name="username"]').setValue(' Alice ')
  await wrapper.get('input[name="password"]').setValue(' sample password ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  return wrapper
}

test('submits the credentials and emits the username returned by the server', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  fetchMock.mockResolvedValue(Response.json({ username: 'alice' }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitLogin()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  expect(request.url).toBe(`${window.location.origin}/api/auth/login`)
  expect(request.method).toBe('POST')
  expect(request.headers.get('Content-Type')).toBe('application/json')
  expect(await request.json()).toEqual({
    username: ' Alice ',
    password: ' sample password ',
  })
  expect(wrapper.emitted('signed-in')).toEqual([['alice']])
})

test.each([
  { status: 401, message: 'Неверное имя пользователя или пароль' },
  { status: 429, message: 'Слишком много попыток. Попробуйте позже.' },
  { status: 500, message: 'Не удалось войти. Попробуйте ещё раз.' },
])('shows an error and allows retry after HTTP $status', async ({ status, message }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status })))

  const wrapper = await submitLogin()

  expect(wrapper.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
})
