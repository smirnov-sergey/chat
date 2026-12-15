import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import GroupInviteForm from './GroupInviteForm.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

function stubRequests(ownerId: number) {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: ownerId }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function openForm() {
  const wrapper = mount(GroupInviteForm, { props: { conversationId: 7, currentUserId: 42 } })
  await flushPromises()
  return wrapper
}

test('allows the owner to send invitations to an existing group', async () => {
  const fetchMock = stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 204 }))
  const wrapper = await openForm()
  await wrapper.get('textarea').setValue(' alice, bob\ncarol ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  const [details, invitation] = fetchMock.mock.calls.map(([request]) => request)
  expect(new URL(details.url).pathname).toBe('/api/conversations/7/group')
  expect(invitation.method).toBe('POST')
  expect(new URL(invitation.url).pathname).toBe('/api/conversations/7/invitations')
  expect(await invitation.json()).toEqual({ usernames: ['alice', 'bob', 'carol'] })
  expect(wrapper.get('[role="status"]').text()).toBe('Запрос на приглашение обработан.')
  expect(wrapper.get('textarea').element.value).toBe('')
})

test('hides the invitation form from a regular group member', async () => {
  const fetchMock = stubRequests(8)
  const wrapper = await openForm()

  expect(wrapper.find('form').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('Создать ссылку')
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

test('creates an invite link with the token in the URL fragment and copies it', async () => {
  const fetchMock = stubRequests(42).mockResolvedValueOnce(Response.json({ token: 'test+token' }))
  const wrapper = await openForm()
  const section = wrapper.get('section')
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

  await wrapper.get('section button').trigger('click')
  await flushPromises()

  expect(wrapper.find('section').exists()).toBe(false)
  expect(wrapper.get('[role="alert"]').text()).toBe('Приглашать пользователей может только владелец группы.')
})

test('removes the form if the server rejects an outdated owner permission', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 403 }))
  const wrapper = await openForm()
  await wrapper.get('textarea').setValue('alice')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Приглашать пользователей может только владелец группы.')
  expect(wrapper.find('form').exists()).toBe(false)
})

test('keeps entered usernames when the server cannot find an invitee', async () => {
  stubRequests(42).mockResolvedValueOnce(new Response(null, { status: 404 }))
  const wrapper = await openForm()
  await wrapper.get('textarea').setValue('unknown_user')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Проверьте имена пользователей и доступ к группе.')
  expect(wrapper.get('textarea').element.value).toBe('unknown_user')
})
