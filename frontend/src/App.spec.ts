import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App.vue'
import AuthForm from './AuthForm.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

function stubFetch({
  health = Response.json({ status: 'ok' }),
  profile = new Response(null, { status: 401 }),
  conversations = Response.json([]),
  invitations = Response.json([]),
  logout = new Response(null, { status: 204 }),
} = {}) {
  const fetchMock = vi.fn(async (request: Request) => {
    const path = new URL(request.url).pathname
    if (path === '/api/health') {
      return health
    }
    if (path === '/api/users/me') {
      return profile
    }
    if (path === '/api/conversations') {
      return conversations
    }
    if (path === '/api/conversations/invitations') {
      return invitations
    }
    if (path === '/api/auth/logout') {
      return logout
    }
    throw new Error(`Unexpected request: ${path}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

test('shows the Chat heading and reports the server status after loading', async () => {
  const fetchMock = stubFetch()

  const wrapper = mount(App)

  expect(wrapper.get('main h1').text()).toBe('Chat')
  expect(wrapper.text()).toContain('Проверяем ответ сервера…')
  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/health` }),
  )

  await flushPromises()

  expect(wrapper.text()).toContain('Сервер отвечает: ok')
})

test.each([
  { reason: 'returns an HTTP error', response: new Response(null, { status: 503 }) },
  { reason: 'returns an unexpected status', response: Response.json({ status: 'unknown' }) },
])('shows an error when the server $reason', async ({ response }) => {
  stubFetch({ health: response })

  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.text()).toContain('Не удалось получить статус сервера')
})

test('restores a signed-in user from the current profile', async () => {
  const fetchMock = stubFetch({ profile: Response.json({ username: 'alice' }) })
  const wrapper = mount(App)

  expect(wrapper.text()).toContain('Проверяем сессию…')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/users/me` }),
  )

  await flushPromises()

  expect(wrapper.text()).toContain('Вы вошли как alice')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
})

test('shows the login form when there is no active session', async () => {
  stubFetch()
  const wrapper = mount(App)

  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
})

test('returns to login if the session expires while loading conversations', async () => {
  stubFetch({
    profile: Response.json({ username: 'alice' }),
    conversations: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
  expect(wrapper.text()).not.toContain('Вы вошли как alice')
})

test('returns to login if the session expires while loading group invitations', async () => {
  stubFetch({
    profile: Response.json({ username: 'alice' }),
    invitations: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
})

test('reports a profile request failure while the session state is unknown', async () => {
  stubFetch({ profile: new Response(null, { status: 500 }) })
  const wrapper = mount(App)

  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось проверить сессию')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
})

test('shows the login form after the server confirms logout', async () => {
  const fetchMock = stubFetch({ profile: Response.json({ username: 'alice' }) })
  const wrapper = mount(App)
  await flushPromises()

  const logoutButton = wrapper.get('button')
  expect(logoutButton.text()).toBe('Выйти')
  await logoutButton.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'POST', url: `${window.location.origin}/api/auth/logout` }),
  )
  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
})

test('keeps the signed-in state and allows retry when logout fails', async () => {
  stubFetch({
    profile: Response.json({ username: 'alice' }),
    logout: new Response(null, { status: 500 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  await wrapper.get('button').trigger('click')
  await flushPromises()

  expect(wrapper.text()).toContain('Вы вошли как alice')
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось выйти. Попробуйте ещё раз.')
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
})
