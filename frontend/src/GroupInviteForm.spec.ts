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
  expect(fetchMock).toHaveBeenCalledTimes(1)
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
