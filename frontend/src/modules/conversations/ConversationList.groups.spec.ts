import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import GroupLeaveAction from '../groups/GroupLeaveAction.vue'
import type { ConversationMessage } from './messagesApi'
import { stubEventSource } from '../../test/stubEventSource'
import { setupListTests, mountList, aliceConversation, groupConversation, message } from './listTestSupport'
import { conversationListResponse } from '../../test/conversationListResponse'

setupListTests()

test('updates and resets group read receipts from list events without reloading open history', async () => {
  const streams = stubEventSource()
  const message = {
    id: 12, conversation_id: groupConversation.id, sender_user_id: 1, kind: 'sent',
    text: 'Привет группе!', created_at: '2026-12-15T10:00:00Z',
  } satisfies ConversationMessage
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockResolvedValueOnce(conversationListResponse([{ ...groupConversation, group_max_read_message_id: message.id }]))
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  const history = wrapper.getComponent(ConversationHistory)
  await history.get('textarea').setValue('Черновик')
  expect(history.get('.message-read-receipt').attributes('aria-label')).toBe('Отправлено')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(history.get('.message-read-receipt').attributes('aria-label')).toBe('Прочитано')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(history.get('.message-read-receipt').attributes('aria-label')).toBe('Отправлено')
  expect(history.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledTimes(5)
})

test('refreshes open readers even when the group marker is unchanged, and stops after closing', async () => {
  const streams = stubEventSource()
  const sent = message(12, groupConversation.id, 'Привет группе!')
  const group = { ...groupConversation, group_max_read_message_id: sent.id }
  const anna = { user_id: 2, username: 'anna' }
  const petr = { user_id: 3, username: 'petr' }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(conversationListResponse([group]))
    .mockResolvedValueOnce(Response.json({ messages: [sent], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 1 }))
    .mockResolvedValueOnce(Response.json([anna]))
    .mockResolvedValueOnce(conversationListResponse([group]))
    .mockResolvedValueOnce(Response.json([anna, petr]))
    .mockResolvedValueOnce(conversationListResponse([group]))
    .mockResolvedValueOnce(Response.json([petr]))
    .mockResolvedValueOnce(conversationListResponse([group]))
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(conversationListResponse([group]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  const history = wrapper.getComponent(ConversationHistory)
  await history.get('textarea').setValue('Черновик')
  await history.get('.message-readers-button').trigger('click')
  await flushPromises()
  expect(history.findAll('.reader-list li').map((reader) => reader.text())).toEqual(['anna'])

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(history.findAll('.reader-list li').map((reader) => reader.text())).toEqual(['anna', 'petr'])
  expect(history.get('.message-read-receipt').text()).toBe('✓✓')

  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()
  expect(history.findAll('.reader-list li').map((reader) => reader.text())).toEqual(['petr'])

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(history.find('.reader-list').exists()).toBe(false)
  expect(history.get('.message-readers [role="alert"]').text()).toBe('Список прочитавших недоступен.')

  await history.get('.readers-close').trigger('click')
  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(history.find('.message-readers').exists()).toBe(false)
  expect(history.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledTimes(11)
})

test.each([204, 404])('closes the group after the leave request returns HTTP %i', async (status) => {
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([groupConversation, aliceConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockResolvedValueOnce(new Response(null, { status }))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  const action = wrapper.getComponent(GroupLeaveAction)
  await action.get('button').trigger('click')
  await action.get('button').trigger('click')
  await flushPromises()

  const request = fetchMock.mock.calls[3][0]
  expect(request.method).toBe('DELETE')
  expect(new URL(request.url).pathname).toBe('/api/conversations/9/members/1')
  expect(request.body).toBeNull()
  expect(fetchMock).toHaveBeenCalledTimes(5)
  expect(wrapper.findComponent(ConversationHistory).exists()).toBe(false)
  expect(wrapper.findAll('li button').map((button) => button.text())).toEqual(['Алиса'])
})

test('closes an open group when SSE refreshes the list without it', async () => {
  const streams = stubEventSource()
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockResolvedValueOnce(conversationListResponse([]))
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  expect(wrapper.findComponent(ConversationHistory).exists()).toBe(true)

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()

  expect(wrapper.get('li button').text()).toBe(groupConversation.title)
  expect(wrapper.findComponent(ConversationHistory).exists()).toBe(false)
})

test('preserves an open group while an invalidated list refresh omits it', async () => {
  const streams = stubEventSource()
  let finishRefresh!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finishRefresh = resolve })
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  await wrapper.getComponent(ConversationHistory).get('textarea').setValue('Черновик группы')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  streams[0].dispatchEvent(new Event('conversations_changed'))
  finishRefresh(conversationListResponse([]))
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(5)
  expect(wrapper.getComponent(ConversationHistory).get('textarea').element.value).toBe('Черновик группы')
})

test('refreshes both group titles after renaming and preserves the message draft', async () => {
  const renamedGroup = { ...groupConversation, title: 'Наша команда' }
  const details = {
    id: groupConversation.id,
    type: 'group',
    name: groupConversation.title,
    created_at: groupConversation.created_at,
    owner_user_id: 1,
  }
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json(details))
    .mockResolvedValueOnce(Response.json({ ...details, name: renamedGroup.title }))
    .mockResolvedValueOnce(conversationListResponse([renamedGroup]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  const history = wrapper.getComponent(ConversationHistory)
  await history.get('textarea').setValue('Черновик')
  const form = wrapper.get('form[aria-labelledby="rename-group-title"]')
  expect(form.get('input').element.value).toBe(groupConversation.title)

  await form.get('input').setValue(' Наша команда ')
  await form.trigger('submit')
  await flushPromises()

  const request = fetchMock.mock.calls[3][0]
  expect(request.method).toBe('PATCH')
  expect(new URL(request.url).pathname).toBe('/api/conversations/9/group/name')
  expect(await request.json()).toEqual({ name: ' Наша команда ' })
  expect(wrapper.get('li button').text()).toBe(renamedGroup.title)
  expect(history.get('h2').text()).toBe(renamedGroup.title)
  expect(history.get('textarea').element.value).toBe('Черновик')
  expect(form.get('input').element.value).toBe(renamedGroup.title)
})
