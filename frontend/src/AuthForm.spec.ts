import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import AuthForm from './AuthForm.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

async function submitAuth(mode: 'login' | 'register' = 'login') {
  const wrapper = mount(AuthForm)
  if (mode === 'register') {
    await wrapper.get('button[type="button"]').trigger('click')
    await wrapper.get('input[name="name"]').setValue(' Alice Example ')
  }
  await wrapper.get('input[name="username"]').setValue(' Alice ')
  await wrapper.get('input[name="password"]').setValue(' sample password ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  return wrapper
}

test('submits the credentials and emits the username returned by the server', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  fetchMock.mockResolvedValue(Response.json({ id: 1, username: 'alice' }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitAuth()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  expect(request.url).toBe(`${window.location.origin}/api/auth/login`)
  expect(request.method).toBe('POST')
  expect(request.headers.get('Content-Type')).toBe('application/json')
  expect(await request.json()).toEqual({
    username: ' Alice ',
    password: ' sample password ',
  })
  expect(wrapper.emitted('signed-in')).toEqual([[{ id: 1, username: 'alice' }]])
})

test.each([
  { status: 401, message: 'Неверное имя пользователя или пароль' },
  { status: 429, message: 'Слишком много попыток. Попробуйте позже.' },
  { status: 500, message: 'Не удалось войти. Попробуйте ещё раз.' },
])('shows an error and allows retry after HTTP $status', async ({ status, message }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status })))

  const wrapper = await submitAuth()

  expect(wrapper.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
})

test('registers a user and emits the username from the created profile', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  fetchMock.mockResolvedValue(Response.json({ id: 1, username: 'alice' }, { status: 201 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitAuth('register')

  expect(fetchMock).toHaveBeenCalledTimes(1)
  const request = fetchMock.mock.calls[0][0]
  expect(request.url).toBe(`${window.location.origin}/api/auth/register`)
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({
    username: ' Alice ',
    name: ' Alice Example ',
    password: ' sample password ',
  })
  expect(wrapper.emitted('signed-in')).toEqual([[{ id: 1, username: 'alice' }]])
})

test.each([
  { status: 400, message: 'Проверьте имя пользователя, имя и пароль.' },
  { status: 409, message: 'Это имя пользователя уже занято.' },
  { status: 429, message: 'Слишком много попыток. Попробуйте позже.' },
])('keeps the registration form open after HTTP $status', async ({ status, message }) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status })))

  const wrapper = await submitAuth('register')

  expect(wrapper.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.get('form button').text()).toBe('Зарегистрироваться')
  expect(wrapper.emitted('signed-in')).toBeUndefined()
})
