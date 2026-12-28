import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import AuthForm from './AuthForm.vue'
import { currentUser } from '../../test/currentUser'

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

test('submits the credentials and emits the profile returned by the server', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  fetchMock.mockResolvedValue(Response.json(currentUser))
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
  expect(wrapper.emitted('signed-in')).toEqual([[currentUser]])
})

test('exposes the pending sign-in state and temporarily disables the form actions', async () => {
  let finishRequest: ((response: Response) => void) | undefined
  const pendingRequest = new Promise<Response>((resolve) => {
    finishRequest = resolve
  })
  vi.stubGlobal('fetch', vi.fn().mockReturnValue(pendingRequest))
  const wrapper = mount(AuthForm)
  await wrapper.get('input[name="username"]').setValue('alice')
  await wrapper.get('input[name="password"]').setValue('sample password')
  await wrapper.get('form').trigger('submit')

  expect(wrapper.get('form').attributes('aria-busy')).toBe('true')
  expect(wrapper.get('button[type="submit"]').text()).toBe('Входим…')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('button[type="button"]').attributes('disabled')).toBeDefined()

  finishRequest?.(Response.json(currentUser))
  await flushPromises()

  expect(wrapper.get('form').attributes('aria-busy')).toBe('false')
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

test('registers a user and emits the created profile', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
  fetchMock.mockResolvedValue(Response.json(currentUser, { status: 201 }))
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
  expect(wrapper.emitted('signed-in')).toEqual([[currentUser]])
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
