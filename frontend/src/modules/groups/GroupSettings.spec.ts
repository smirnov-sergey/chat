import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import GroupLeaveAction from './GroupLeaveAction.vue'
import GroupMembers from './GroupMembers.vue'
import GroupSettings from './GroupSettings.vue'
import UserAutocomplete from '../users/UserAutocomplete.vue'
import UserMultiSelect from '../users/UserMultiSelect.vue'

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function stubRequests(ownerId: number) {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: ownerId }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function openForm() {
  const wrapper = mount(GroupSettings, {
    props: { conversationId: 7, currentUserId: 42, name: 'Команда' },
  })
  await flushPromises()
  return wrapper
}

async function selectInvitee(wrapper: Awaited<ReturnType<typeof openForm>>, username: string) {
  wrapper.getComponent(UserMultiSelect).getComponent(UserAutocomplete).vm.$emit('select', {
    id: 8, username, name: username,
  })
  await flushPromises()
}

test('allows the owner to send invitations to an existing group', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const users = [
    { id: 8, username: 'alex', name: 'Алексей' },
    { id: 9, username: 'alex_1', name: 'Александр' },
  ]
  let finishInvitation!: (response: Response) => void
  const fetchMock = stubRequests(42)
    .mockResolvedValueOnce(Response.json(users))
    .mockResolvedValueOnce(Response.json(users))
    .mockReturnValueOnce(new Promise<Response>((resolve) => { finishInvitation = resolve }))
  const wrapper = await openForm()
  expect(wrapper.get('[aria-labelledby="group-settings-title"] h2').text()).toBe('Настройки группы')
  const form = wrapper.get('form[aria-labelledby="invite-group-title"]')
  const input = form.get('input')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  await form.findAll('[role="option"]')[0].trigger('click')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  expect(form.findAll('[role="option"]')).toHaveLength(1)
  await form.get('[role="option"]').trigger('click')
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(form.get('.field-hint').text()).toBe('Выбрано 2 из 50')

  await form.trigger('submit')
  await form.trigger('submit')
  expect(fetchMock).toHaveBeenCalledTimes(4)
  expect(input.attributes('disabled')).toBeDefined()
  expect(form.get('[aria-label="Удалить alex"]').attributes('disabled')).toBeDefined()
  const [details, firstSearch, secondSearch, invitation] = fetchMock.mock.calls.map(([request]) => request)
  expect(new URL(details.url).pathname).toBe('/api/conversations/7/group')
  for (const search of [firstSearch, secondSearch]) {
    expect(new URL(search.url).pathname).toBe('/api/users/search')
    expect(new URL(search.url).searchParams.get('q')).toBe('alex')
  }
  expect(invitation.method).toBe('POST')
  expect(new URL(invitation.url).pathname).toBe('/api/conversations/7/invitations')
  expect(await invitation.json()).toEqual({ usernames: ['alex', 'alex_1'] })

  finishInvitation(new Response(null, { status: 204 }))
  await flushPromises()
  expect(wrapper.get('[role="status"]').text()).toBe('Запрос на приглашение обработан.')
  expect(form.find('[aria-label="Выбранные пользователи"]').exists()).toBe(false)
  expect(input.element.value).toBe('')
  expect(wrapper.findComponent(GroupLeaveAction).exists()).toBe(false)
})

test('requires at least one selected user before sending invitations', async () => {
  const fetchMock = stubRequests(42)
  const wrapper = await openForm()
  await wrapper.get('form[aria-labelledby="invite-group-title"]').trigger('submit')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(wrapper.get('[role="alert"]').text()).toBe('Укажите от 1 до 50 имён пользователей.')
})

test('reports an expired session from the invitation user search', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const fetchMock = stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openForm()
  const input = wrapper.get('#existing-group-invitees')
  await input.trigger('focus')
  await input.setValue('alex')
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test('hides owner controls from a regular group member', async () => {
  const fetchMock = stubRequests(8)
  const wrapper = await openForm()

  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('Создать ссылку')
  expect(wrapper.text()).not.toContain('Отозвать ссылку')
  expect(wrapper.text()).not.toContain('Переименовать группу')
  expect(wrapper.findComponent(GroupMembers).exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

test('loads and refreshes the group member list on demand', async () => {
  const owner = { user_id: 42, username: 'boris' }
  const anna = { user_id: 8, username: 'anna' }
  const fetchMock = stubRequests(42)
    .mockResolvedValueOnce(Response.json([anna, owner]))
    .mockResolvedValueOnce(Response.json([owner]))
  const wrapper = await openForm()
  const members = wrapper.getComponent(GroupMembers)
  expect(fetchMock).toHaveBeenCalledTimes(1)

  await members.get('button').trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('GET')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/group/members')
  expect(members.findAll('li > span').map((item) => item.text())).toEqual(['anna', 'boris (владелец)'])

  await members.get('ul + button').trigger('click')
  await flushPromises()
  expect(members.findAll('li').map((item) => item.text())).toEqual(['boris (владелец)'])
})

test.each([
  { status: 404, message: 'Список участников недоступен.' },
  { status: 503, message: 'Не удалось загрузить список участников.' },
])('allows retrying the member list after HTTP $status', async ({ status, message }) => {
  stubRequests(42)
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(Response.json([{ user_id: 42, username: 'boris' }]))
  const wrapper = await openForm()
  const members = wrapper.getComponent(GroupMembers)

  await members.get('button').trigger('click')
  await flushPromises()
  expect(members.get('[role="alert"]').text()).toBe(message)

  await members.get('button').trigger('click')
  await flushPromises()
  expect(members.find('[role="alert"]').exists()).toBe(false)
  expect(members.get('li').text()).toBe('boris (владелец)')
})

test('reports an expired session when loading the member list returns 401', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openForm()
  await wrapper.getComponent(GroupMembers).get('button').trigger('click')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
})

async function openMembersForAction(...responses: Response[]) {
  const owner = { user_id: 42, username: 'boris' }
  const anna = { user_id: 8, username: 'anna' }
  const carol = { user_id: 9, username: 'carol' }
  const fetchMock = stubRequests(42).mockResolvedValueOnce(Response.json([anna, owner, carol]))
  for (const response of responses) {
    fetchMock.mockResolvedValueOnce(response)
  }
  const wrapper = await openForm()
  const members = wrapper.getComponent(GroupMembers)
  await members.get('button').trigger('click')
  await flushPromises()
  return { wrapper, members, fetchMock }
}

test('excludes only the chosen member after confirmation', async () => {
  const { members, fetchMock } = await openMembersForAction(new Response(null, { status: 204 }))
  expect(members.find('[aria-label="Исключить boris"]').exists()).toBe(false)
  const removeCarol = members.get('[aria-label="Исключить carol"]')
  await removeCarol.trigger('click')
  expect(members.text()).toContain('Исключить carol из группы?')
  expect(fetchMock).toHaveBeenCalledTimes(2)

  await members.get('li div button + button').trigger('click')
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(members.findAll('li')).toHaveLength(3)

  await members.get('[aria-label="Исключить carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[2][0]
  expect(request.method).toBe('DELETE')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/members/9')
  expect(request.body).toBeNull()
  expect(members.findAll('li > span').map((item) => item.text())).toEqual(['anna', 'boris (владелец)'])
  expect(members.get('[role="status"]').text()).toBe('Участник carol исключён.')
})

test('refreshes the member list if the removal returns 404', async () => {
  const { members, fetchMock } = await openMembersForAction(
    new Response(null, { status: 404 }),
    Response.json([{ user_id: 42, username: 'boris' }]),
  )
  await members.get('[aria-label="Исключить carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[3][0]
  expect(request.method).toBe('GET')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/group/members')
  expect(members.get('li').text()).toBe('boris (владелец)')
})

test('keeps the selected member and offers retry after a failed removal', async () => {
  const { members } = await openMembersForAction(new Response(null, { status: 503 }))
  await members.get('[aria-label="Исключить carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  expect(members.findAll('li')).toHaveLength(3)
  expect(members.get('li div button').attributes('disabled')).toBeUndefined()
  expect(members.get('[role="alert"]').text()).toContain('Не удалось подтвердить исключение')
})

test.each([401, 403])('handles lost access when the removal returns HTTP %i', async (status) => {
  const { wrapper, members } = await openMembersForAction(new Response(null, { status }))
  await members.get('[aria-label="Исключить carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  if (status === 401) {
    expect(wrapper.emitted('session-expired')).toHaveLength(1)
  } else {
    expect(wrapper.findComponent(GroupMembers).exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('Исключать участников может только владелец группы.')
  }
})

test('transfers ownership only after confirmation and switches to member controls', async () => {
  const { wrapper, members, fetchMock } = await openMembersForAction(
    Response.json({
      id: 7,
      type: 'group',
      name: 'Команда',
      owner_user_id: 9,
      created_at: '2026-12-15T10:00:00Z',
    }),
  )
  expect(members.find('[aria-label="Передать владение пользователю boris"]').exists()).toBe(false)
  const transferButton = '[aria-label="Передать владение пользователю carol"]'
  await members.get(transferButton).trigger('click')
  expect(members.text()).toContain('Передать владение группой пользователю carol?')
  expect(fetchMock).toHaveBeenCalledTimes(2)

  await members.get('li div button + button').trigger('click')
  expect(fetchMock).toHaveBeenCalledTimes(2)

  await members.get(transferButton).trigger('click')
  const confirm = members.get('li div button')
  expect(confirm.text()).toBe('Подтвердить передачу')
  await confirm.trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[2][0]
  expect(request.method).toBe('PUT')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/group/owner')
  expect(await request.json()).toEqual({ user_id: 9 })
  expect(wrapper.findComponent(GroupMembers).exists()).toBe(false)
  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.getComponent(GroupLeaveAction).text()).toContain('Выйти из группы')
  expect(wrapper.get('[role="status"]').text()).toBe('Новый владелец группы — carol.')
})

test('keeps the confirmation open after an unconfirmed transfer', async () => {
  const { wrapper, members } = await openMembersForAction(new Response(null, { status: 503 }))
  await members.get('[aria-label="Передать владение пользователю carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  expect(members.get('[role="alert"]').text()).toContain('Не удалось подтвердить передачу владения')
  expect(members.get('li div button').attributes('disabled')).toBeUndefined()
  expect(wrapper.findComponent(GroupLeaveAction).exists()).toBe(false)
})

test('refreshes members when the transfer target is no longer available', async () => {
  const { members } = await openMembersForAction(
    new Response(null, { status: 404 }),
    Response.json([{ user_id: 42, username: 'boris' }]),
  )
  await members.get('[aria-label="Передать владение пользователю carol"]').trigger('click')
  await members.get('li div button').trigger('click')
  await flushPromises()

  expect(members.find('li div').exists()).toBe(false)
  expect(members.findAll('li > span').map((item) => item.text())).toEqual(['boris (владелец)'])
})

test('allows a group member to cancel leaving without a request', async () => {
  const fetchMock = stubRequests(8)
  const wrapper = await openForm()
  const action = wrapper.getComponent(GroupLeaveAction)
  await action.get('button').trigger('click')
  expect(action.get('button').text()).toBe('Подтвердить выход')
  await action.get('button + button').trigger('click')

  expect(action.get('button').text()).toBe('Выйти из группы')
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

test.each([
  { status: 409, message: 'Чтобы выйти из группы, сначала передайте владение другому участнику.' },
  { status: 503, message: 'Не удалось подтвердить выход. Попробуйте ещё раз.' },
])('keeps the group open when leaving returns HTTP $status', async ({ status, message }) => {
  stubRequests(8).mockResolvedValueOnce(new Response(null, { status }))
  const wrapper = await openForm()
  const action = wrapper.getComponent(GroupLeaveAction)
  await action.get('button').trigger('click')
  await action.get('button').trigger('click')
  await flushPromises()

  expect(action.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.emitted('left')).toBeUndefined()
})

test('reports an expired session when leaving returns 401', async () => {
  stubRequests(8).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openForm()
  const action = wrapper.getComponent(GroupLeaveAction)
  await action.get('button').trigger('click')
  await action.get('button').trigger('click')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
})

test('creates an invite link with the token in the URL fragment and copies it', async () => {
  const fetchMock = stubRequests(42).mockResolvedValueOnce(Response.json({ token: 'test+token' }))
  const wrapper = await openForm()
  const section = wrapper.get('.group-invite-link')
  await section.get('button').trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('POST')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/invite')
  expect(request.body).toBeNull()
  const link = new URL(section.get('input').element.value)
  expect(link.origin).toBe(window.location.origin)
  expect(link.pathname).toBe('/')
  expect(link.search).toBe('')
  expect(new URLSearchParams(link.hash.slice(1)).get('invite')).toBe('test+token')

  const writeText = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  await section.get('input + button').trigger('click')
  await flushPromises()

  expect(writeText).toHaveBeenCalledExactlyOnceWith(link.href)
  expect(section.get('[role="status"]').text()).toBe('Ссылка скопирована.')
})

test('hides the invite link tool when ownership changes before issuing a link', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 403 }))
  const wrapper = await openForm()

  await wrapper.get('.group-invite-link button').trigger('click')
  await flushPromises()

  expect(wrapper.find('.group-invite-link').exists()).toBe(false)
  expect(wrapper.get('[role="alert"]').text()).toBe('Приглашать пользователей может только владелец группы.')
})

test('revokes an existing link even when it is not shown in the form', async () => {
  const fetchMock = stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openForm()
  const section = wrapper.get('.group-invite-link')
  expect(section.find('input').exists()).toBe(false)

  const revoke = section.get('button + button')
  expect(revoke.text()).toBe('Отозвать ссылку')
  await revoke.trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('DELETE')
  expect(new URL(request.url).pathname).toBe('/api/conversations/7/invite')
  expect(request.body).toBeNull()
  expect(section.get('[role="status"]').text()).toBe('Приглашение по ссылке отключено.')
})

test('keeps the displayed link until the server confirms revocation', async () => {
  stubRequests(42)
    .mockResolvedValueOnce(Response.json({ token: 'test-token' }))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openForm()
  const section = wrapper.get('.group-invite-link')
  await section.get('button').trigger('click')
  await flushPromises()
  const link = section.get('input').element.value

  await section.get('button + button').trigger('click')
  await flushPromises()

  expect(section.get('[role="alert"]').text()).toContain('Не удалось подтвердить отзыв ссылки')
  expect(section.get('input').element.value).toBe(link)

  await section.get('button + button').trigger('click')
  await flushPromises()

  expect(section.find('input').exists()).toBe(false)
  expect(section.find('[role="alert"]').exists()).toBe(false)
  expect(section.get('[role="status"]').text()).toBe('Приглашение по ссылке отключено.')
})

test('reports an expired session when revocation returns 401', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openForm()
  await wrapper.get('.group-invite-link button + button').trigger('click')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
})

test('hides link management when revocation returns 403', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 403 }))
  const wrapper = await openForm()
  await wrapper.get('.group-invite-link button + button').trigger('click')
  await flushPromises()

  expect(wrapper.find('.group-invite-link').exists()).toBe(false)
  expect(wrapper.get('[role="alert"]').text()).toContain('только владелец группы')
})

test('removes the form if the server rejects an outdated owner permission', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 403 }))
  const wrapper = await openForm()
  await selectInvitee(wrapper, 'alice')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Приглашать пользователей может только владелец группы.')
  expect(wrapper.find('form').exists()).toBe(false)
})

test('keeps selected users when the server cannot find an invitee', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 404 }))
  const wrapper = await openForm()
  await selectInvitee(wrapper, 'unknown_user')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Проверьте имена пользователей и доступ к группе.')
  expect(wrapper.get('[aria-label="Выбранные пользователи"]').text()).toContain('unknown_user')
})

test.each([
  { status: 400, message: 'Укажите название от 1 до 100 символов.' },
  { status: 404, message: 'Группа недоступна.' },
  { status: 503, message: 'Не удалось сохранить название. Попробуйте ещё раз.' },
])('keeps the entered group name after HTTP $status', async ({ status, message }) => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status }))
  const wrapper = await openForm()
  const form = wrapper.get('form[aria-labelledby="rename-group-title"]')

  await form.get('input').setValue('Новое название')
  await form.trigger('submit')
  await flushPromises()

  expect(form.get('[role="alert"]').text()).toBe(message)
  expect(form.get('input').element.value).toBe('Новое название')
  expect(wrapper.emitted('renamed')).toBeUndefined()
})

test('reports an expired session when renaming returns 401', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 401 }))
  const wrapper = await openForm()
  const form = wrapper.get('form[aria-labelledby="rename-group-title"]')

  await form.get('input').setValue('Новое название')
  await form.trigger('submit')
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toHaveLength(1)
})

test('hides owner controls when renaming returns 403', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 403 }))
  const wrapper = await openForm()
  const form = wrapper.get('form[aria-labelledby="rename-group-title"]')

  await form.get('input').setValue('Новое название')
  await form.trigger('submit')
  await flushPromises()

  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.get('[role="alert"]').text()).toContain('только её владелец')
})
