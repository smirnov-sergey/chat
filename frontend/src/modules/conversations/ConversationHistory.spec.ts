import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import type { ConversationMessage } from './messagesApi'
import { currentUser } from '../../test/currentUser'
import { stubEventSource } from '../../test/stubEventSource'
import { setupHistoryTests, draft, savedMessage, savedReadMarker, incomingForReading, stubVisibleMessages, stubFetch, historyProps, openHistory } from './historyTestSupport'

setupHistoryTests()

test('distinguishes incoming, outgoing, and system messages', async () => {
  const incoming = { ...savedMessage, id: 11, sender_user_id: 2, sender_username: 'boris', text: 'Входящее' }
  const system = { ...savedMessage, id: 10, kind: 'joined_by_link', text: 'Участник вступил в группу' } satisfies ConversationMessage
  stubFetch([savedMessage, incoming, system])
  const wrapper = await openHistory()

  const [notice, received, sent] = wrapper.findAll('.message')
  expect(notice.classes()).toContain('message-system')
  expect(notice.find('time').exists()).toBe(false)
  expect(received.classes()).not.toContain('message-outgoing')
  expect(sent.classes()).toContain('message-outgoing')
  expect(sent.get('time').attributes('datetime')).toBe(savedMessage.created_at)
  expect(notice.find('.message-author').exists()).toBe(false)
  expect(received.get('.message-author').text()).toBe('boris')
  expect(sent.get('.message-author').text()).toBe(currentUser.username)
})

test('omits the author label in saved messages', async () => {
  stubFetch([{ ...savedMessage, sender_username: currentUser.username }])
  const wrapper = await openHistory(true, 'personal')

  expect(wrapper.get('.message-text').text()).toBe(draft.trim())
  expect(wrapper.find('.message-author').exists()).toBe(false)
})

test('shows author usernames for group messages when identity is available', async () => {
  const incoming = { ...savedMessage, id: 11, sender_user_id: 2, sender_username: 'boris', text: 'Входящее' }
  const system = { ...incoming, id: 10, kind: 'joined_by_link', text: 'Участник вступил в группу' } satisfies ConversationMessage
  const legacy = { ...savedMessage, id: 9, sender_user_id: 2, text: 'Сообщение без имени автора' }
  stubFetch([savedMessage, incoming, system, legacy])
  const wrapper = await openHistory(true, 'group')

  const [unlabeled, notice, received, sent] = wrapper.findAll('.message')
  expect(unlabeled.find('.message-author').exists()).toBe(false)
  expect(notice.find('.message-author').exists()).toBe(false)
  expect(received.get('.message-author').text()).toBe('boris')
  expect(sent.get('.message-author').text()).toBe(currentUser.username)
})

test.each(['direct', 'group'] as const)('shows each consecutive author once and marks the series in %s history', async (type) => {
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([
    { ...incoming, id: 17 },
    { ...incoming, id: 16, kind: 'joined_by_link' },
    { ...incoming, id: 15 },
    { ...savedMessage, id: 14 },
    { ...incoming, id: 13 },
    { ...incoming, id: 12, sender_username: undefined },
    { ...incoming, id: 11 },
  ])
  const wrapper = await openHistory(true, type)

  const messages = wrapper.findAll('.message')
  const authors = messages.map((message) =>
    message.element.querySelector('.message-author')?.textContent?.trim(),
  )
  expect(authors).toEqual([
    'boris', undefined, undefined, currentUser.username, 'boris', undefined, 'boris',
  ])
  expect(messages.map((message) => message.classes('message-continuation'))).toEqual([
    false, true, true, false, false, false, false,
  ])
  expect(messages.map((message) => message.classes('message-continues'))).toEqual([
    true, true, false, false, false, false, false,
  ])
})

test('shows local dates and starts a new author series at midnight', async () => {
  const beforeMidnight = { ...savedMessage, created_at: new Date(2026, 11, 15, 23, 59).toISOString() }
  const afterMidnight = { ...savedMessage, id: 13, created_at: new Date(2026, 11, 16, 0, 1).toISOString() }
  stubFetch([afterMidnight, beforeMidnight])
  const wrapper = await openHistory()

  const rows = wrapper.findAll('.message-list > li')
  expect(rows).toHaveLength(4)
  expect(rows[0].get('time').attributes('datetime')).toBe('2026-12-15')
  expect(rows[0].text()).toContain('15 декабря')
  expect(rows[1].get('.message-author').text()).toBe(currentUser.username)
  expect(rows[1].classes()).not.toContain('message-continues')
  expect(rows[2].get('time').attributes('datetime')).toBe('2026-12-16')
  expect(rows[2].text()).toContain('16 декабря')
  expect(rows[3].get('.message-author').text()).toBe(currentUser.username)
  expect(rows[3].classes()).not.toContain('message-continuation')
})

test('groups dates and author runs across the boundary when older messages are loaded', async () => {
  const currentDay = new Date(2026, 11, 16, 10).toISOString()
  const previousDay = new Date(2026, 11, 15, 10).toISOString()
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([{ ...incoming, id: 12, created_at: currentDay }], 12).mockResolvedValueOnce(Response.json({
    messages: [{ ...incoming, id: 11, created_at: currentDay }, { ...incoming, id: 10, created_at: previousDay }],
    next_cursor: null,
  }))
  const wrapper = await openHistory()
  expect(wrapper.get('.message-author').text()).toBe('boris')

  await wrapper.get('.history-body button').trigger('click')
  await flushPromises()

  expect(wrapper.findAll('.message-day time').map((day) => day.attributes('datetime'))).toEqual([
    '2026-12-15', '2026-12-16',
  ])
  const [, older, newer] = wrapper.findAll('.message')
  expect(older.get('.message-author').text()).toBe('boris')
  expect(newer.find('.message-author').exists()).toBe(false)
  expect(older.classes()).not.toContain('message-continuation')
  expect(older.classes()).toContain('message-continues')
  expect(newer.classes()).toContain('message-continuation')
  expect(newer.classes()).not.toContain('message-continues')
})

test('loads the first unread message outside the latest page and catches up without counting existing unread messages', async () => {
  const firstUnread = { ...savedMessage, id: 12, sender_user_id: 2, text: 'Первое непрочитанное' }
  const latest = { ...firstUnread, id: 80, text: 'Последнее сообщение' }
  const fetchMock = stubFetch([latest], latest.id)
    .mockResolvedValueOnce(Response.json({ messages: [firstUnread], next_cursor: firstUnread.id }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true, firstUnreadMessageId: firstUnread.id },
  })
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '', '?after_id=11', '?after_id=12',
  ])
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    firstUnread.text, latest.text,
  ])
  expect(wrapper.get('.history-body button').text()).toBe('Загрузить более ранние сообщения')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  expect(wrapper.get('.unread-messages-divider').element.nextElementSibling?.getAttribute('data-message-id')).toBe('12')
})

test('preserves the unread boundary while the open conversation is marked as read', async () => {
  const incoming = { ...savedMessage, sender_user_id: 2, sender_username: 'boris' }
  stubFetch([{ ...incoming, id: 13 }, incoming])
  const wrapper = mount(ConversationHistory, {
    props: { ...historyProps, conversationType: 'direct', isVisible: true, firstUnreadMessageId: 13 },
  })
  await flushPromises()
  await wrapper.setProps({ firstUnreadMessageId: undefined })

  const divider = wrapper.get('.unread-messages-divider')
  expect(divider.text()).toBe('Непрочитанные сообщения')
  expect(divider.element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  expect(wrapper.findAll('.message-author').map((author) => author.text())).toEqual(['boris', 'boris'])

  await wrapper.setProps({ isVisible: false })
  await wrapper.setProps({ isVisible: true })
  expect(wrapper.find('.unread-messages-divider').exists()).toBe(false)
})

test('marks and counts distinct incoming messages while reading older history', async () => {
  const [incoming, another, latest] = [13, 16, 17].map((id) => ({
    ...savedMessage,
    id,
    sender_user_id: 2,
  }))
  const system = { ...incoming, id: 14, kind: 'joined_by_link' }
  const outgoing = { ...savedMessage, id: 15 }
  const streams = stubEventSource()
  stubFetch([savedMessage])
    .mockResolvedValueOnce(Response.json({ messages: [incoming, system, outgoing], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [incoming, another], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  const wrapper = await openHistory()
  const [stream] = streams
  const history = wrapper.get('.history-body')
  Object.defineProperties(history.element, {
    scrollHeight: { value: 800 },
    clientHeight: { value: 200 },
  })
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)

  history.element.scrollTop = 100
  await history.trigger('scroll')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('1')
  const divider = () => wrapper.get('.new-messages-divider')
  expect(divider().text()).toBe('Новые сообщения')
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('2')
  expect(wrapper.findAll('.new-messages-divider')).toHaveLength(1)
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('13')
  expect(history.element.scrollTop).toBe(100)

  await wrapper.get('.jump-to-latest').trigger('click')
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)
  expect(wrapper.find('.new-messages-divider').exists()).toBe(false)
  history.element.scrollTop = 100
  await history.trigger('scroll')
  expect(wrapper.find('.new-message-count').exists()).toBe(false)
  stream.dispatchEvent(new Event('messages_changed'))
  await flushPromises()
  expect(wrapper.get('.new-message-count').text()).toBe('1')
  expect(divider().element.nextElementSibling?.getAttribute('data-message-id')).toBe('17')

  history.element.scrollTop = 600
  await history.trigger('scroll')
  expect(wrapper.find('.jump-to-latest').exists()).toBe(false)
  expect(wrapper.find('.new-messages-divider').exists()).toBe(false)
})

test('prepends older messages using each returned cursor until the history ends', async () => {
  stubVisibleMessages()
  const markRead = vi.fn(savedReadMarker)
  const fetchMock = stubFetch([{ ...incomingForReading, text: 'Четвёртое' }], 12, markRead)
    .mockResolvedValueOnce(Response.json({
      messages: [
        { ...savedMessage, id: 11, text: 'Третье' },
        { ...savedMessage, id: 10, text: 'Второе' },
      ],
      next_cursor: 10,
    }))
    .mockResolvedValueOnce(Response.json({
      messages: [{ ...savedMessage, id: 9, text: 'Первое' }],
      next_cursor: null,
    }))
  const wrapper = await openHistory()

  for (let page = 0; page < 2; page++) {
    await wrapper.get('.history-body button[type="button"]').trigger('click')
    await flushPromises()
  }

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=10',
  ])
  expect(wrapper.findAll('.message-text').map((item) => item.text())).toEqual([
    'Первое',
    'Второе',
    'Третье',
    'Четвёртое',
  ])
  expect(wrapper.find('.load-older-messages').exists()).toBe(false)
  expect(markRead).toHaveBeenCalledTimes(1)
})

test('keeps visible messages and retries the same cursor after an older page fails', async () => {
  const fetchMock = stubFetch([savedMessage], savedMessage.id)
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  const wrapper = await openHistory()

  await wrapper.get('.history-body button[type="button"]').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить более ранние сообщения.')
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())

  await wrapper.get('.history-body button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => new URL(request.url).search)).toEqual([
    '',
    '?before_id=12',
    '?before_id=12',
  ])
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
})
