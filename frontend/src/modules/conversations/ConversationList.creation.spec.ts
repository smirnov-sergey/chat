import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import UserAutocomplete from '../users/UserAutocomplete.vue'
import UserMultiSelect from '../users/UserMultiSelect.vue'
import type { UserSearchResult } from '../users/api'
import { setupListTests, mountList, aliceConversation, favoritesConversation, groupConversation } from './listTestSupport'
import { conversationListResponse } from '../../test/conversationListResponse'

setupListTests()

async function submitDirectDialog() {
  const wrapper = mountList()
  await flushPromises()
  wrapper.get('details').element.open = true
  await wrapper.get('input[name="recipient_username"]').setValue(' Alice ')
  await wrapper.get('form[aria-label="Начать прямой диалог"]').trigger('submit')
  await flushPromises()
  return wrapper
}

test('starts a direct dialogue by username and reloads the list', async () => {
  const { id, type, created_at } = aliceConversation
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(conversationListResponse([aliceConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(fetchMock).toHaveBeenCalledTimes(3)
  const request = fetchMock.mock.calls[1][0]
  expect(request.url).toBe(`${window.location.origin}/api/conversations/direct`)
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ recipient_username: ' Alice ' })
  expect(fetchMock).toHaveBeenNthCalledWith(
    3,
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/conversations` }),
  )
  expect(wrapper.get('li').text()).toBe('Алиса')
})

test('starts a direct dialogue with the user selected from autocomplete', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const conversation = { ...aliceConversation, title: 'Борис' }
  const { id, type, created_at } = conversation
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(Response.json([{ id: 2, username: 'boris', name: 'Борис' }]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(conversationListResponse([conversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  wrapper.get('details').element.open = true
  const form = wrapper.get('form[aria-label="Начать прямой диалог"]')
  const input = form.get<HTMLInputElement>('input[name="recipient_username"]')
  await input.trigger('focus')
  await input.setValue('bor')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  const searchRequest = fetchMock.mock.calls[1][0]
  expect(new URL(searchRequest.url).pathname).toBe('/api/users/search')
  expect(new URL(searchRequest.url).searchParams.get('q')).toBe('bor')
  expect(form.get('[role="option"]').text()).toContain('Борис')
  await form.get('[role="option"]').trigger('click')
  expect(input.element.value).toBe('boris')
  expect(form.find('[role="listbox"]').exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledTimes(2)

  await form.trigger('submit')
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(4)
  const request = fetchMock.mock.calls[2][0]
  expect(new URL(request.url).pathname).toBe('/api/conversations/direct')
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ recipient_username: 'boris' })
  expect(input.element.value).toBe('')
  expect(form.get('[role="status"]').text()).toBe('Диалог готов.')
  expect(wrapper.get('.conversation-list').text()).toContain('Борис')
})

test('reports an expired session from the direct dialogue user search', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  wrapper.get('details').element.open = true
  const input = wrapper.get('input[name="recipient_username"]')
  await input.trigger('focus')
  await input.setValue('bor')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test.each([
  { status: 400, message: 'Проверьте имя пользователя. Диалог с собой недоступен.' },
  { status: 404, message: 'Диалог недоступен. Проверьте имя пользователя собеседника.' },
])('keeps the form open after HTTP $status', async ({ status, message }) => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(new Response(null, { status }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  const form = wrapper.get('form[aria-label="Начать прямой диалог"]')
  expect(form.get('[role="alert"]').text()).toBe(message)
  expect(form.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test('reports an expired session when starting a direct dialogue returns HTTP 401', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('creates favorites on demand and opens its history after refreshing the list', async () => {
  const { id, type, created_at } = favoritesConversation
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(conversationListResponse([favoritesConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(1)

  const openButton = wrapper.get('button[type="button"]')
  expect(openButton.text()).toBe('Открыть «Избранное»')
  await openButton.trigger('click')
  await flushPromises()

  const requests = fetchMock.mock.calls.map(([request]) => [request.method, new URL(request.url).pathname])
  expect(requests).toEqual([
    ['GET', '/api/conversations'],
    ['POST', '/api/conversations/personal'],
    ['GET', '/api/conversations'],
    ['GET', '/api/conversations/6/messages'],
  ])
  expect(fetchMock.mock.calls[1][0].body).toBeNull()
  expect(wrapper.get('li button').attributes('aria-current')).toBe('true')
  expect(wrapper.getComponent(ConversationHistory).get('h2').text()).toBe('Избранное')
  expect(wrapper.text()).not.toContain('Открыть «Избранное»')
})

test('opens existing favorites from the list without creating another conversation', async () => {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([favoritesConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.text()).not.toContain('Открыть «Избранное»')

  await wrapper.get('li button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'GET'])
  expect(wrapper.getComponent(ConversationHistory).get('h2').text()).toBe('Избранное')
})

test('allows retrying when favorites cannot be opened', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось открыть «Избранное». Попробуйте ещё раз.')
  expect(wrapper.get('button[type="button"]').attributes('disabled')).toBeUndefined()
})

const groupInvitees: UserSearchResult[] = [
  { id: 2, username: 'boris', name: 'Борис' },
  { id: 3, username: 'carol', name: 'Каролина' },
  { id: 4, username: 'petr', name: 'Пётр' },
]

async function fillGroupForm(invitees: UserSearchResult[]) {
  const wrapper = mountList()
  await flushPromises()
  wrapper.get('details + details').element.setAttribute('open', '')
  const form = wrapper.get('form[aria-labelledby="create-group-title"]')
  await form.get('input').setValue(' Команда ')
  const autocomplete = wrapper.getComponent(UserMultiSelect).getComponent(UserAutocomplete)
  for (const invitee of invitees) {
    autocomplete.vm.$emit('select', invitee)
    await flushPromises()
  }
  return { wrapper, form }
}

test('creates a group with invitations and opens its history after refreshing the list', async () => {
  let confirmCreation: (response: Response) => void = () => {
    throw new Error('Group creation response is not pending')
  }
  const pendingResponse = new Promise<Response>((resolve) => {
    confirmCreation = resolve
  })
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockReturnValueOnce(pendingResponse)
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ id: 9, type: 'group', owner_user_id: 1 }))
  vi.stubGlobal('fetch', fetchMock)

  const { wrapper, form } = await fillGroupForm(groupInvitees)
  await form.trigger('submit')
  await form.trigger('submit')

  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.url).toBe(`${window.location.origin}/api/conversations/group`)
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ name: ' Команда ', usernames: ['boris', 'carol', 'petr'] })
  expect(form.get('#group-invitees').attributes('disabled')).toBeDefined()
  expect(form.get('[aria-label="Удалить boris"]').attributes('disabled')).toBeDefined()

  const { id, type, created_at, title } = groupConversation
  confirmCreation(
    Response.json({ id, type, created_at, name: title, owner_user_id: 1 }, { status: 201 }),
  )
  await flushPromises()

  expect(wrapper.get('li button').text()).toBe('Команда')
  expect(wrapper.get('li button').attributes('aria-current')).toBe('true')
  expect(wrapper.getComponent(ConversationHistory).get('h2').text()).toBe('Команда')
  expect(wrapper.find('form[aria-labelledby="invite-group-title"]').exists()).toBe(true)
  expect(form.find('[aria-label="Выбранные пользователи"]').exists()).toBe(false)
})

test('requires at least one invitee before sending a group creation request', async () => {
  const fetchMock = vi.fn().mockResolvedValueOnce(conversationListResponse([]))
  vi.stubGlobal('fetch', fetchMock)
  const { form } = await fillGroupForm([])

  await form.trigger('submit')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(form.get('[role="alert"]').text()).toBe('Укажите от 1 до 49 приглашённых пользователей.')
})

test.each([
  {
    status: 400,
    message: 'Проверьте название и имена пользователей. Укажите каждого приглашённого один раз.',
  },
  { status: 404, message: 'Один или несколько приглашённых пользователей не найдены.' },
])('keeps the group form after HTTP $status', async ({ status, message }) => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(new Response(null, { status }))
  vi.stubGlobal('fetch', fetchMock)
  const { form } = await fillGroupForm([groupInvitees[0]])

  await form.trigger('submit')
  await flushPromises()

  expect(form.get('[role="alert"]').text()).toBe(message)
  expect(form.get('input').element.value).toBe(' Команда ')
  expect(form.get('[aria-label="Выбранные пользователи"]').text()).toContain('boris')
})
