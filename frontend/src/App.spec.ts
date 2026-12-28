import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import App from './App.vue'
import AuthForm from './modules/auth/AuthForm.vue'
import ConversationHistory from './modules/conversations/ConversationHistory.vue'
import ConversationList from './modules/conversations/ConversationList.vue'
import GroupInvitations from './modules/groups/GroupInvitations.vue'
import JoinGroupInvitation from './modules/groups/JoinGroupInvitation.vue'
import type { ConversationMessage } from './modules/conversations/messagesApi'
import type { Notification } from './modules/notifications/api'
import { currentUser } from './test/currentUser'
import { stubEventSource } from './test/stubEventSource'
import { conversationListResponse } from './test/conversationListResponse'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const group = {
  id: 3,
  type: 'group',
  title: 'Команда',
  created_at: '2026-12-14T10:00:00Z',
  last_message: null,
  has_unread: false,
}

function stubFetch({
  health = Response.json({ status: 'ok' }),
  profile = new Response(null, { status: 401 }),
  photo = new Response(null, { status: 404 }),
  conversations = conversationListResponse([]),
  conversationsAfterAcceptance = conversationListResponse([]),
  invitations = Response.json([]),
  join = new Response(null, { status: 404 }),
  notifications = Response.json({ notifications: [], next_cursor: null }),
  logout = new Response(null, { status: 204 }),
} = {}) {
  let invitationAccepted = false
  const fetchMock = vi.fn(async (request: Request) => {
    const path = new URL(request.url).pathname
    if (path === '/api/health') {
      return health
    }
    if (path === '/api/users/me') {
      return profile
    }
    if (path === `/api/users/${currentUser.id}/photo`) {
      return photo
    }
    if (path === '/api/conversations') {
      return (invitationAccepted ? conversationsAfterAcceptance : conversations).clone()
    }
    if (path === '/api/conversations/8/messages' || path === '/api/conversations/3/messages') {
      return Response.json({ messages: [], next_cursor: null })
    }
    if (path === '/api/conversations/3/group') {
      return Response.json({ id: 3, type: 'group', name: 'Команда', owner_user_id: 2 })
    }
    if (path === '/api/conversations/invitations') {
      return invitationAccepted ? Response.json([]) : invitations
    }
    if (path === '/api/conversations/invitations/3' && request.method === 'PATCH') {
      invitationAccepted = true
      return new Response(null, { status: 204 })
    }
    if (path === '/api/conversations/join' && request.method === 'POST') {
      invitationAccepted = join.ok
      return join
    }
    if (path === '/api/auth/logout') {
      return logout
    }
    if (path === '/api/notifications') {
      return notifications
    }
    throw new Error(`Unexpected request: ${path}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

test('shows no server status while checking health or after a successful response', async () => {
  const fetchMock = stubFetch()

  const wrapper = mount(App)

  expect(wrapper.get('main h1').text()).toBe('Chat')
  expect(wrapper.find('.server-error').exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/health` }),
  )

  await flushPromises()

  expect(wrapper.get('header').text()).toBe('Chat')
  expect(wrapper.find('.server-error').exists()).toBe(false)
})

test.each([
  { reason: 'returns an HTTP error', response: new Response(null, { status: 503 }) },
  { reason: 'returns an unexpected status', response: Response.json({ status: 'unknown' }) },
])('shows an error when the server $reason', async ({ response }) => {
  stubFetch({ health: response })

  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.get('.server-error[role="alert"]').text()).toBe('Сервер недоступен.')
})

test('restores a signed-in user from the current profile', async () => {
  const fetchMock = stubFetch({ profile: Response.json(currentUser) })
  const wrapper = mount(App)

  expect(wrapper.text()).toContain('Проверяем сессию…')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/users/me` }),
  )

  await flushPromises()

  expect(wrapper.text()).toContain('Вы вошли как alice')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
  expect(wrapper.get('header').findAll('button').map((button) => button.text())).toEqual([
    'Уведомления', 'Профиль', 'Выйти',
  ])

  const toggle = wrapper.get('button[aria-controls="current-profile"]')
  const profile = wrapper.get('#current-profile')
  expect(profile.attributes('hidden')).toBeDefined()
  await toggle.trigger('click')
  await flushPromises()

  expect(toggle.attributes('aria-expanded')).toBe('true')
  expect(profile.attributes('hidden')).toBeUndefined()
  expect(profile.text()).toContain('Фото профиля не загружено.')
  expect(profile.find('[role="alert"]').exists()).toBe(false)
  expect(profile.findAll('dd').slice(0, 2).map((field) => field.text())).toEqual([
    currentUser.name,
    currentUser.username,
  ])
  expect(profile.get('time').attributes('datetime')).toBe(currentUser.created_at)
  const profileRequests = fetchMock.mock.calls.filter(([request]) => new URL(request.url).pathname === '/api/users/me')
  expect(profileRequests).toHaveLength(1)

  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('false')
  expect(profile.attributes('hidden')).toBeDefined()
})

test('loads the current profile photo on demand and releases its URL when closing', async () => {
  const createObjectURL = vi.fn<(photo: Blob) => string>().mockReturnValue('blob:profile-photo')
  const revokeObjectURL = vi.fn<(url: string) => void>()
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL = createObjectURL
    static revokeObjectURL = revokeObjectURL
  })

  const fetchMock = stubFetch({
    profile: Response.json(currentUser),
    photo: new Response(new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]), {
      headers: { 'Content-Type': 'image/png' },
    }),
  })
  const wrapper = mount(App)
  await flushPromises()
  const photoRequest = expect.objectContaining({
    method: 'GET',
    url: `${window.location.origin}/api/users/${currentUser.id}/photo`,
  })
  expect(fetchMock).not.toHaveBeenCalledWith(photoRequest)

  const toggle = wrapper.get('button[aria-controls="current-profile"]')
  await toggle.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledWith(photoRequest)
  expect(createObjectURL).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ type: 'image/png', size: 8 }))
  const image = wrapper.get('#current-profile img')
  expect(image.attributes('src')).toBe('blob:profile-photo')
  expect(image.attributes('alt')).toBe('Фото профиля')

  await toggle.trigger('click')

  expect(wrapper.find('#current-profile img').exists()).toBe(false)
  expect(revokeObjectURL).toHaveBeenCalledExactlyOnceWith('blob:profile-photo')
})

test('returns to login if the profile photo request reports an expired session', async () => {
  stubFetch({
    profile: Response.json(currentUser),
    photo: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()
  await wrapper.get('button[aria-controls="current-profile"]').trigger('click')
  await flushPromises()

  expect(wrapper.findComponent(AuthForm).exists()).toBe(true)
  expect(wrapper.find('#current-profile').exists()).toBe(false)
})

test('shows the login form when there is no active session', async () => {
  stubFetch()
  const wrapper = mount(App)

  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
  expect(wrapper.find('button[aria-controls="current-profile"]').exists()).toBe(false)
})

test('loads notifications only after opening the list and returns to login on HTTP 401', async () => {
  const fetchMock = stubFetch({
    profile: Response.json(currentUser),
    notifications: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()
  const request = expect.objectContaining({ url: `${window.location.origin}/api/notifications` })
  expect(fetchMock).not.toHaveBeenCalledWith(request)
  expect(wrapper.find('#notification-list').exists()).toBe(false)

  const toggle = wrapper.get('button[aria-expanded="false"]')
  expect(toggle.text()).toBe('Уведомления')
  await toggle.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledWith(request)
  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
  expect(wrapper.find('#notification-list').exists()).toBe(false)
})

test('refreshes open notifications on conversation changes and stream reconnection', async () => {
  const streams = stubEventSource()
  const fetchMock = stubFetch({ profile: Response.json(currentUser) })
  const fallback = fetchMock.getMockImplementation()!
  let notifications = [{
    id: 1,
    conversation_id: 3,
    conversation_message_id: 2,
    kind: 'user_mention',
    read_at: null,
    created_at: '2026-12-15T10:00:00Z',
  }]
  fetchMock.mockImplementation(async (request) => new URL(request.url).pathname === '/api/notifications'
    ? Response.json({ notifications, next_cursor: null })
    : fallback(request))
  const wrapper = mount(App)
  await flushPromises()
  const stream = streams[0]
  const notificationRequests = () => fetchMock.mock.calls.filter(([request]) => new URL(request.url).pathname === '/api/notifications')
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(notificationRequests()).toHaveLength(0)

  const toggle = wrapper.get('button[aria-expanded="false"]')
  await toggle.trigger('click')
  await flushPromises()
  expect(wrapper.get('#notification-list').text()).toContain('Вас упомянули в сообщении')

  notifications = []
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('#notification-list').text()).toContain('У вас пока нет уведомлений.')
  expect(notificationRequests()).toHaveLength(2)

  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  expect(notificationRequests()).toHaveLength(3)

  await toggle.trigger('click')
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(notificationRequests()).toHaveLength(3)
})

test('refreshes group previews and mention notifications on edit and worker signals and after reconnecting', async () => {
  const streams = stubEventSource()
  const original = {
    id: 2, conversation_id: group.id, sender_user_id: 2, kind: 'sent',
    text: 'Сообщение без упоминания', created_at: '2026-12-15T10:00:00Z',
  } satisfies ConversationMessage
  let preview: ConversationMessage = original
  const invitation = {
    id: 1, conversation_id: group.id, conversation_message_id: null, kind: 'group_invitation',
    read_at: original.created_at, created_at: original.created_at,
  } satisfies Notification
  const mention = { ...invitation, id: 2, conversation_message_id: original.id, kind: 'user_mention', read_at: null } satisfies Notification
  let notifications: Notification[] = [invitation]
  const fetchMock = stubFetch({ profile: Response.json(currentUser) })
  const fallback = fetchMock.getMockImplementation()!
  fetchMock.mockImplementation(async (request) => {
    switch (new URL(request.url).pathname) {
      case '/api/conversations':
        return conversationListResponse([{ ...group, last_message: preview }])
      case '/api/notifications':
        return Response.json({ notifications, next_cursor: null })
      default:
        return fallback(request)
    }
  })
  const wrapper = mount(App)
  await flushPromises()
  const toggle = wrapper.get('button[aria-expanded="false"]')
  await toggle.trigger('click')
  await flushPromises()
  const stream = streams[0]
  const panel = wrapper.get('#notification-list')
  const mentionTitle = 'Вас упомянули в сообщении'
  expect(panel.text()).not.toContain(mentionTitle)
  expect(wrapper.get('.conversation-preview').text()).toBe(original.text)

  preview = { ...original, text: `@${currentUser.username} Привет`, edited_at: '2026-12-15T10:05:00Z' }
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(preview.text)
  expect(wrapper.get('.conversation-preview-line .message-edited-indicator').text()).toBe('изменено')
  expect(panel.text()).not.toContain(mentionTitle)

  // The queued mention is committed after the edit and invalidates the recipient's list again.
  notifications = [mention, invitation]
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(panel.get('li.notification-unread').text()).toContain(mentionTitle)

  preview = { ...preview, text: 'Упоминание удалено', edited_at: '2026-12-15T10:06:00Z' }
  notifications = [invitation]
  stream.dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(preview.text)
  expect(panel.text()).not.toContain(mentionTitle)
  expect(panel.get('.notification-state').text()).toBe('Прочитано')

  preview = { ...preview, text: `@${currentUser.username} снова`, edited_at: '2026-12-15T10:07:00Z' }
  notifications = [{ ...mention, id: 3 }, invitation]
  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(preview.text)
  expect(wrapper.get('.conversation-preview-line .message-edited-indicator').text()).toBe('изменено')
  expect(panel.get('li.notification-unread').text()).toContain(mentionTitle)
  expect(fetchMock.mock.calls.filter(([request]) => new URL(request.url).pathname === '/api/notifications')).toHaveLength(5)
})

test('returns to login if the session expires while loading conversations', async () => {
  stubFetch({
    profile: Response.json(currentUser),
    conversations: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
  expect(wrapper.text()).not.toContain('Вы вошли как alice')
})

test('returns to login if the session expires while loading group invitations', async () => {
  stubFetch({
    profile: Response.json(currentUser),
    invitations: new Response(null, { status: 401 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
})

test('refreshes conversations after accepting a group invitation and keeps the open draft', async () => {
  const direct = {
    id: 8,
    type: 'direct',
    title: 'Алиса',
    created_at: '2026-12-14T10:00:00Z',
    last_message: null,
    has_unread: false,
  }
  stubFetch({
    profile: Response.json({ ...currentUser, username: 'boris', name: 'Борис' }),
    conversations: conversationListResponse([direct]),
    conversationsAfterAcceptance: conversationListResponse([group, direct]),
    invitations: Response.json([
      { conversation_id: 3, group_name: 'Команда', created_at: '2026-12-15T10:00:00Z' },
    ]),
  })

  const wrapper = mount(App)
  await flushPromises()
  const list = wrapper.getComponent(ConversationList)
  await list.get('li button').trigger('click')
  await flushPromises()
  await wrapper.getComponent(ConversationHistory).get('textarea').setValue('Черновик')

  await wrapper.getComponent(GroupInvitations).get('li button').trigger('click')
  await flushPromises()

  expect(list.findAll('li button').map((button) => button.text())).toEqual(['Команда', 'Алиса'])
  expect(wrapper.getComponent(ConversationHistory).get('textarea').element.value).toBe('Черновик')
})

describe('joining from a group invitation link', () => {
  let previousUrl: string
  const joinPath = '/api/conversations/join'
  const token = 'A'.repeat(43)
  const inviteHash = `#invite=${token}`

  beforeEach(() => {
    previousUrl = window.location.href
    window.history.replaceState(null, '', `/?source=chat${inviteHash}`)
  })
  afterEach(() => window.history.replaceState(null, '', previousUrl))

  test('keeps the invitation through login and opens the group after confirmation', async () => {
    const fetchMock = stubFetch({
      conversationsAfterAcceptance: conversationListResponse([group]),
      invitations: Response.json([
        { conversation_id: group.id, group_name: group.title, created_at: group.created_at },
      ]),
      join: Response.json({ id: group.id, type: 'group', name: group.title, owner_user_id: 2 }),
    })
    const wrapper = mount(App)
    const joinRequests = () => fetchMock.mock.calls
      .map(([request]) => request)
      .filter((request) => new URL(request.url).pathname === joinPath)

    await flushPromises()
    expect(wrapper.text()).toContain('Войдите или зарегистрируйтесь')
    expect(wrapper.findComponent(JoinGroupInvitation).exists()).toBe(false)

    wrapper.getComponent(AuthForm).vm.$emit('signed-in', currentUser)
    await flushPromises()
    expect(wrapper.getComponent(GroupInvitations).text()).toContain(group.title)
    const confirmation = wrapper.getComponent(JoinGroupInvitation)
    expect(joinRequests()).toHaveLength(0)

    await confirmation.get('button').trigger('click')
    await flushPromises()

    expect(joinRequests()).toHaveLength(1)
    expect(await joinRequests()[0]?.json()).toEqual({ token })
    expect(wrapper.getComponent(ConversationHistory).props('conversationId')).toBe(group.id)
    expect(wrapper.getComponent(GroupInvitations).text()).toContain('Нет входящих приглашений.')
    expect(wrapper.findComponent(JoinGroupInvitation).exists()).toBe(false)
    expect(window.location.search).toBe('?source=chat')
    expect(window.location.hash).toBe('')
  })

  test('returns to login and keeps the link when the join request returns 401', async () => {
    stubFetch({
      profile: Response.json(currentUser),
      join: new Response(null, { status: 401 }),
    })
    const wrapper = mount(App)
    await flushPromises()

    await wrapper.getComponent(JoinGroupInvitation).get('button').trigger('click')
    await flushPromises()

    expect(wrapper.findComponent(AuthForm).exists()).toBe(true)
    expect(window.location.hash).toBe(inviteHash)
  })

  test.each([
    { status: 404, message: 'Ссылка недействительна или отозвана.' },
    { status: 409, message: 'В группе нет свободных мест.' },
    { status: 503, message: 'Не удалось подтвердить вступление. Попробуйте ещё раз.' },
  ])('shows the join error for HTTP $status', async ({ status, message }) => {
    stubFetch({
      profile: Response.json(currentUser),
      join: new Response(null, { status }),
    })
    const wrapper = mount(App)
    await flushPromises()

    const confirmation = wrapper.getComponent(JoinGroupInvitation)
    await confirmation.get('button').trigger('click')
    await flushPromises()

    expect(confirmation.get('[role="alert"]').text()).toBe(message)
    expect(wrapper.findComponent(ConversationHistory).exists()).toBe(false)
    expect(window.location.hash).toBe(inviteHash)
  })

  test('dismisses the link without making a join request', async () => {
    const fetchMock = stubFetch({ profile: Response.json(currentUser) })
    const wrapper = mount(App)
    await flushPromises()

    const cancel = wrapper.getComponent(JoinGroupInvitation).findAll('button')
      .find((button) => button.text() === 'Отмена')
    expect(cancel).toBeDefined()
    await cancel?.trigger('click')

    expect(fetchMock).not.toHaveBeenCalledWith(
      expect.objectContaining({ url: `${window.location.origin}${joinPath}` }),
    )
    expect(wrapper.findComponent(JoinGroupInvitation).exists()).toBe(false)
    expect(window.location.hash).toBe('')
  })

  test('picks up a new invitation while Chat is already open', async () => {
    window.history.replaceState(null, '', '/')
    stubFetch({ profile: Response.json(currentUser) })
    const wrapper = mount(App)
    await flushPromises()
    expect(wrapper.findComponent(JoinGroupInvitation).exists()).toBe(false)

    window.history.replaceState(null, '', '/#invite=new-token')
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    await flushPromises()

    expect(wrapper.getComponent(JoinGroupInvitation).props('token')).toBe('new-token')
  })
})

test('reports a profile request failure while the session state is unknown', async () => {
  stubFetch({ profile: new Response(null, { status: 500 }) })
  const wrapper = mount(App)

  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось проверить сессию')
  expect(wrapper.findComponent(AuthForm).exists()).toBe(false)
})

test('shows the login form after the server confirms logout', async () => {
  const fetchMock = stubFetch({ profile: Response.json(currentUser) })
  const wrapper = mount(App)
  await flushPromises()

  await wrapper.get('button[aria-controls="current-profile"]').trigger('click')
  expect(wrapper.get('#current-profile').attributes('hidden')).toBeUndefined()
  const logoutButton = wrapper.get('.session-logout')
  expect(logoutButton.text()).toBe('Выйти')
  await logoutButton.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledWith(
    expect.objectContaining({ method: 'POST', url: `${window.location.origin}/api/auth/logout` }),
  )
  expect(wrapper.getComponent(AuthForm).get('button[type="submit"]').text()).toBe('Войти')
  expect(wrapper.find('#current-profile').exists()).toBe(false)
})

test('keeps the signed-in state and allows retry when logout fails', async () => {
  stubFetch({
    profile: Response.json(currentUser),
    logout: new Response(null, { status: 500 }),
  })
  const wrapper = mount(App)
  await flushPromises()

  await wrapper.get('.session-logout').trigger('click')
  await flushPromises()

  expect(wrapper.text()).toContain('Вы вошли как alice')
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось выйти. Попробуйте ещё раз.')
  expect(wrapper.get('.session-logout').attributes('disabled')).toBeUndefined()
})
