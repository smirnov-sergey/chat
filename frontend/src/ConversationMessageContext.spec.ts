import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationMessageContext from './ConversationMessageContext.vue'
import type { ConversationMessage } from './api/conversations'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())
afterEach(() => vi.restoreAllMocks())

const message = {
  id: 12, conversation_id: 8, sender_user_id: 2, sender_username: 'boris', kind: 'sent',
  text: 'Найденное сообщение', created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage

function openContext() {
  return mount(ConversationMessageContext, { props: { conversationId: 8, messageId: 12 } })
}

test('focuses and positions the selected message among ordinary and system records', async () => {
  const earlier = { ...message, id: 11, kind: 'joined_by_link', text: 'Вступление в группу' }
  const later = { ...message, id: 13, text: 'Следующее' }
  const edited = { ...message, edited_at: '2026-12-15T10:05:00Z' }
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [earlier], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [edited, later], next_cursor: null })))
  const focus = vi.spyOn(HTMLElement.prototype, 'focus')
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100)
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(40)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    return new DOMRect(0, this.dataset.contextMessageId === '12' ? 200 : 50, 100, 40)
  })
  const wrapper = openContext()
  await flushPromises()
  const rows = wrapper.findAll('.message-context-list li')

  expect(rows.map((row) => row.attributes('data-context-message-id'))).toEqual(['11', '12', '13'])
  expect(rows[0].classes()).toContain('context-message-system')
  expect(rows[0].find('time').exists()).toBe(false)
  expect(rows[1].classes()).toContain('context-message-selected')
  expect(rows[1].get('time').attributes('datetime')).toBe(message.created_at)
  expect(rows[1].get('.message-timestamp .message-edited-indicator').text()).toBe('изменено')
  expect(rows[0].find('.message-edited-indicator').exists()).toBe(false)
  expect(rows[2].find('.message-edited-indicator').exists()).toBe(false)
  expect(focus).toHaveBeenCalledWith({ preventScroll: true })
  expect(wrapper.get('.message-context-body').element.scrollTop).toBe(120)
})

test('allows retrying after a context request fails', async () => {
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить историю вокруг сообщения.')

  await wrapper.get('.message-context-retry').trigger('click')
  await flushPromises()
  expect(wrapper.get('.context-message-selected p').text()).toBe(message.text)
  expect(fetchMock).toHaveBeenCalledTimes(4)
})

test('shows an unavailable message error when the anchor is absent', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [{ ...message, id: 13 }], next_cursor: null })))
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение недоступно.')
  expect(wrapper.find('.message-context-list').exists()).toBe(false)
})

test('propagates session expiration while loading context', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null })))
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('removes deleted neighbours and reports when the selected message is deleted', async () => {
  const older = { ...message, id: 11 }
  const newer = { ...message, id: 13 }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [newer], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  await wrapper.setProps({ deletionRevision: 1 })
  await flushPromises()
  expect(wrapper.findAll('[data-context-message-id]').map((item) => item.attributes('data-context-message-id'))).toEqual(['12', '13'])
  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=10')
  await wrapper.setProps({ deletionRevision: 2 })
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение недоступно.')
  expect(wrapper.emitted('message-unavailable')).toEqual([[12]])
})
