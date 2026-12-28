import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import ConversationList from './ConversationList.vue'
import GroupLeaveAction from '../groups/GroupLeaveAction.vue'
import UserAutocomplete from '../users/UserAutocomplete.vue'
import UserMultiSelect from '../users/UserMultiSelect.vue'
import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'
import type { UserSearchResult } from '../users/api'
import { stubEventSource } from '../../test/stubEventSource'

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function mountList() {
  return mount(ConversationList, { props: { currentUserId: 1, currentUsername: 'alice' } })
}

const aliceConversation = {
  id: 8,
  type: 'direct',
  title: 'Алиса',
  created_at: '2026-12-14T10:00:00Z',
  last_message: null,
  has_unread: false,
} satisfies ConversationSummary

const favoritesConversation = {
  id: 6,
  type: 'personal',
  title: 'Избранное',
  created_at: '2026-12-13T10:00:00Z',
  last_message: null,
  has_unread: false,
} satisfies ConversationSummary

const imageFile = { id: 21, filename: 'photo.png', size: 128, mime_type: 'image/png', metadata: { image_width: 256, image_height: 128 } }

test('refreshes the conversation list when the stream opens and reopens', async () => {
  const streams = stubEventSource()
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json([aliceConversation]))
    .mockResolvedValueOnce(Response.json([favoritesConversation, aliceConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const [stream] = streams
  expect(stream.url).toBe('/api/conversations/events')
  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.get('li button').text()).toBe('Алиса')

  stream.dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.findAll('li button').map((button) => button.text())).toEqual(['Избранное', 'Алиса'])
  expect(fetchMock).toHaveBeenCalledTimes(3)
})

test('coalesces list signals while a refresh is pending and preserves the open draft', async () => {
  const streams = stubEventSource()
  let finishRefresh: ((response: Response) => void) | undefined
  const pendingResponse = new Promise<Response>((resolve) => {
    finishRefresh = resolve
  })
  const initialList = [aliceConversation, favoritesConversation]
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json(initialList))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockReturnValueOnce(pendingResponse)
    .mockResolvedValueOnce(Response.json([favoritesConversation, aliceConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()
  await wrapper.getComponent(ConversationHistory).get('textarea').setValue('Черновик')

  const [listStream] = streams
  listStream.dispatchEvent(new Event('conversations_changed'))
  listStream.dispatchEvent(new Event('conversations_changed'))
  listStream.dispatchEvent(new Event('conversations_changed'))
  expect(fetchMock).toHaveBeenCalledTimes(3)
  finishRefresh?.(Response.json(initialList))
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(4)
  expect(wrapper.findAll('li button').map((button) => button.text())).toEqual(['Избранное', 'Алиса'])
  expect(wrapper.getComponent(ConversationHistory).get('textarea').element.value).toBe('Черновик')
})

test('updates direct read receipts from list events without reloading open history', async () => {
  const streams = stubEventSource()
  const message = {
    id: 12, conversation_id: 8, sender_user_id: 1, kind: 'sent',
    text: 'Привет!', created_at: '2026-12-15T10:00:00Z',
  } satisfies ConversationMessage
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([aliceConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, peer_last_read_message_id: message.id }]))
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
  expect(history.get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledTimes(3)
})

test('closes the list stream when a stream error is followed by HTTP 401', async () => {
  const streams = stubEventSource()
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountList()
  await flushPromises()

  streams[0].dispatchEvent(new Event('error'))
  await flushPromises()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
  expect(streams[0].close).toHaveBeenCalledTimes(1)
})

test('shows conversation titles in the order received from the server', async () => {
  const conversations = [
    {
      id: 7,
      type: 'group',
      title: 'Команда',
      created_at: '2026-12-15T10:00:00Z',
      last_message: null,
      has_unread: false,
    },
    aliceConversation,
    favoritesConversation,
  ] satisfies ConversationSummary[]
  const fetchMock = vi.fn().mockResolvedValue(Response.json(conversations))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  expect(wrapper.get('[role="status"]').text()).toBe('Загружаем переписки…')
  expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ method: 'GET', url: `${window.location.origin}/api/conversations` }),
  )
  await flushPromises()

  expect(wrapper.findAll('li').map((item) => item.text())).toEqual(['Команда', 'Алиса', 'Избранное'])
})

test('describes an unread conversation and updates its badge from list events', async () => {
  const streams = stubEventSource()
  const unreadConversation = { ...aliceConversation, has_unread: true }
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([unreadConversation, favoritesConversation]))
    .mockResolvedValueOnce(Response.json([aliceConversation, favoritesConversation]))
    .mockResolvedValueOnce(Response.json([unreadConversation, favoritesConversation]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const [unread, read] = wrapper.findAll('.conversation-list button')
  expect(unread.attributes('aria-labelledby')).toBe('conversation-title-8')
  expect(unread.get('#conversation-title-8').text()).toBe('Алиса')
  expect(unread.attributes('aria-describedby')).toBe('conversation-unread-8')
  expect(unread.get('#conversation-unread-8').text()).toBe('Непрочитано')
  expect(read.find('.conversation-unread').exists()).toBe(false)

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(unread.find('.conversation-unread').exists()).toBe(false)
  expect(unread.attributes('aria-describedby')).toBeUndefined()

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(unread.get('.conversation-unread').text()).toBe('Непрочитано')
})

test('shows an empty state when the account has no conversations', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([])))
  const wrapper = mountList()
  await flushPromises()

  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})

test('shows a message preview and keeps the conversation forms collapsed by default', async () => {
  const recent = message(12, aliceConversation.id, 'Последнее сообщение')
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
    Response.json([{ ...aliceConversation, last_message: recent }]),
  ))
  const wrapper = mountList()
  await flushPromises()

  const row = wrapper.get('.conversation-list button')
  expect(row.get('.conversation-title').text()).toBe('Алиса')
  expect(row.get('.conversation-preview').text()).toBe(recent.text)
  expect(wrapper.findAll('.sidebar-actions details[open]')).toHaveLength(0)
  expect(wrapper.findAll('.sidebar-actions summary').map((item) => item.text())).toEqual([
    'Новый диалог',
    'Новая группа',
  ])
})

test('shows image previews with and without captions in all conversation types', async () => {
  const direct = { ...aliceConversation, last_message: { ...message(12, 8, ''), file: imageFile }, peer_last_read_message_id: 12 }
  const group = { ...groupConversation, last_message: { ...message(13, 9, 'С прогулки'), sender_user_id: 2, file: { ...imageFile, mime_type: 'image/jpeg', filename: 'photo.jpg' } }, has_unread: true }
  const personal = { ...favoritesConversation, last_message: { ...message(14, 6, 'На память'), file: imageFile, edited_at: '2026-12-15T10:05:00Z' } }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([direct, group, personal])))

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.findAll('.conversation-preview').map((item) => item.text())).toEqual(['Фото', 'Фото: С прогулки', 'Фото: На память'])
  expect(wrapper.get('#conversation-receipt-8').attributes('aria-label')).toBe('Прочитано')
  expect(wrapper.get('#conversation-unread-9').text()).toBe('Непрочитано')
  expect(wrapper.get('#conversation-edited-6').text()).toBe('изменено')
  expect(wrapper.find('.conversation-list img').exists()).toBe(false)
})

test('refreshes an image preview on caption editing, reconnect and deletion', async () => {
  const streams = stubEventSource()
  const earlier = message(11, 8, 'Предыдущее сообщение')
  const photo = { ...message(12, 8, 'Исходная подпись'), file: imageFile }
  const edited = { ...photo, text: 'Новая подпись', edited_at: '2026-12-15T10:05:00Z' }
  const cleared = { ...edited, text: '', edited_at: '2026-12-15T10:10:00Z' }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: photo }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: edited }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: cleared }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: earlier }]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe('Фото: Исходная подпись')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe('Фото: Новая подпись')
  expect(wrapper.get('#conversation-edited-8').text()).toBe('изменено')

  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe('Фото')
  expect(wrapper.get('#conversation-edited-8').text()).toBe('изменено')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(earlier.text)
  expect(wrapper.find('#conversation-edited-8').exists()).toBe(false)
  expect(fetchMock).toHaveBeenCalledTimes(4)
})

test('shows accessible edit indicators for ordinary edited previews', async () => {
  const editedAt = '2026-12-15T10:05:00Z'
  const direct = { ...aliceConversation, last_message: { ...message(12, 8, 'Диалог'), edited_at: editedAt } }
  const group = { ...groupConversation, last_message: { ...message(13, 9, 'Группа'), sender_user_id: 2, edited_at: editedAt } }
  const personal = { ...favoritesConversation, last_message: { ...message(14, 6, 'Заметка'), edited_at: editedAt } }
  const unedited = { ...aliceConversation, id: 20, last_message: message(15, 20, 'Без изменений') }
  const system = { ...groupConversation, id: 21, last_message: { ...message(16, 21, 'Системное'), kind: 'joined_by_link' } }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([direct, group, personal, unedited, system])))

  const wrapper = mountList()
  await flushPromises()
  const rows = wrapper.findAll('.conversation-list button')
  for (const [index, conversation] of [direct, group, personal].entries()) {
    const indicatorId = `conversation-edited-${conversation.id}`
    expect(rows[index].get(`#${indicatorId}`).text()).toBe('изменено')
    expect(rows[index].attributes('aria-describedby')?.split(' ')).toContain(indicatorId)
    expect(rows[index].get('.conversation-preview').text()).toBe(conversation.last_message.text)
  }
  expect(rows[0].attributes('aria-describedby')).toBe('conversation-edited-8 conversation-receipt-8')
  for (const row of rows.slice(3)) {
    expect(row.find('.message-edited-indicator').exists()).toBe(false)
  }
})

test('updates edited previews on list signals and reconnection while preserving read statuses', async () => {
  const streams = stubEventSource()
  const editedAt = '2026-12-15T10:05:00Z'
  const direct = { ...aliceConversation, last_message: message(12, 8, 'Диалог'), peer_last_read_message_id: 12 }
  const group = { ...groupConversation, last_message: { ...message(13, 9, 'Группа'), sender_user_id: 2 }, has_unread: true }
  const personal = { ...favoritesConversation, last_message: message(14, 6, 'Заметка') }
  const edited = [direct, group, personal].map((conversation) => ({
    ...conversation,
    last_message: { ...conversation.last_message, text: `${conversation.last_message.text} изменено`, edited_at: editedAt },
  }))
  const newest = { ...direct, last_message: { ...message(15, 8, 'Новое сообщение'), sender_user_id: 2 } }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([direct, group, personal]))
    .mockResolvedValueOnce(Response.json(edited))
    .mockResolvedValueOnce(Response.json([newest, { ...edited[1], last_message: { ...edited[1].last_message, text: 'Изменено после разрыва' } }, edited[2]]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.find('.message-edited-indicator').exists()).toBe(false)

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.findAll('.conversation-preview').map((item) => item.text())).toEqual(edited.map((item) => item.last_message.text))
  expect(wrapper.findAll('.message-edited-indicator')).toHaveLength(3)
  expect(wrapper.get('#conversation-receipt-8').attributes('aria-label')).toBe('Прочитано')
  expect(wrapper.get('#conversation-unread-9').text()).toBe('Непрочитано')
  expect(wrapper.findAll('.conversation-list button').map((row) => row.attributes('aria-describedby'))).toEqual([
    'conversation-edited-8 conversation-receipt-8', 'conversation-unread-9 conversation-edited-9', 'conversation-edited-6',
  ])

  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.findAll('.conversation-preview').map((item) => item.text())).toEqual(['Новое сообщение', 'Изменено после разрыва', 'Заметка изменено'])
  expect(wrapper.find('#conversation-edited-8').exists()).toBe(false)
  expect(wrapper.find('#conversation-receipt-8').exists()).toBe(false)
  expect(wrapper.findAll('.message-edited-indicator')).toHaveLength(2)
  expect(wrapper.get('#conversation-unread-9').text()).toBe('Непрочитано')
  expect(fetchMock).toHaveBeenCalledTimes(3)
})

test('shows read receipts only for outgoing ordinary previews in direct and group conversations', async () => {
  const direct = { ...aliceConversation, last_message: message(12, 8, 'Диалог'), has_unread: true, peer_last_read_message_id: 11 }
  const group = { ...groupConversation, last_message: message(13, 9, 'Группа'), group_max_read_message_id: 13 }
  const incoming = { ...aliceConversation, id: 20, last_message: { ...message(14, 20, 'Входящее'), sender_user_id: 2 } }
  const system = { ...groupConversation, id: 21, last_message: { ...message(15, 21, 'Системное'), kind: 'joined_by_link' } }
  const personal = { ...favoritesConversation, last_message: message(16, 6, 'Заметка') }
  const empty = { ...groupConversation, id: 22 }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([direct, group, incoming, system, personal, empty])))

  const wrapper = mountList()
  await flushPromises()
  const rows = wrapper.findAll('.conversation-list button')
  expect(rows[0].get('.message-read-receipt').text()).toBe('✓')
  expect(rows[0].get('.message-read-receipt').attributes('aria-label')).toBe('Отправлено')
  expect(rows[0].attributes('aria-describedby')).toBe('conversation-unread-8 conversation-receipt-8')
  expect(rows[1].get('.message-read-receipt').text()).toBe('✓✓')
  expect(rows[1].get('.message-read-receipt').attributes('aria-label')).toBe('Прочитано')
  expect(rows[1].attributes('aria-describedby')).toBe('conversation-receipt-9')
  for (const row of rows.slice(2)) {
    expect(row.find('.message-read-receipt').exists()).toBe(false)
    expect(row.attributes('aria-describedby')).toBeUndefined()
  }
})

test('updates preview read receipts after list events and removes the status for incoming previews', async () => {
  const streams = stubEventSource()
  const direct = { ...aliceConversation, last_message: message(12, 8, 'Диалог') }
  const group = { ...groupConversation, last_message: message(13, 9, 'Группа'), group_max_read_message_id: 13 }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([direct, group]))
    .mockResolvedValueOnce(Response.json([
      { ...direct, peer_last_read_message_id: 12 },
      { ...group, group_max_read_message_id: undefined },
    ]))
    .mockResolvedValueOnce(Response.json([
      { ...direct, last_message: { ...message(14, 8, 'Ответ'), sender_user_id: 2 }, peer_last_read_message_id: 12 },
      { ...group, group_max_read_message_id: undefined },
    ]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.get('#conversation-receipt-8').text()).toBe('✓')
  expect(wrapper.get('#conversation-receipt-9').text()).toBe('✓✓')

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('#conversation-receipt-8').text()).toBe('✓✓')
  expect(wrapper.get('#conversation-receipt-9').text()).toBe('✓')

  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.find('#conversation-receipt-8').exists()).toBe(false)
  expect(wrapper.findAll('.conversation-list button')[0].attributes('aria-describedby')).toBeUndefined()
  expect(wrapper.get('#conversation-receipt-9').text()).toBe('✓')
})

test('allows retrying a failed request', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json([]))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mountList()
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить переписки.')
  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(wrapper.get('[role="status"]').text()).toBe('У вас пока нет переписок.')
})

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
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(Response.json([aliceConversation]))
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
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json([{ id: 2, username: 'boris', name: 'Борис' }]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(Response.json([conversation]))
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
    .mockResolvedValueOnce(Response.json([]))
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
    .mockResolvedValueOnce(Response.json([]))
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
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = await submitDirectDialog()

  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('creates favorites on demand and opens its history after refreshing the list', async () => {
  const { id, type, created_at } = favoritesConversation
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json({ id, type, created_at }))
    .mockResolvedValueOnce(Response.json([favoritesConversation]))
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
    .mockResolvedValueOnce(Response.json([favoritesConversation]))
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
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('button[type="button"]').trigger('click')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось открыть «Избранное». Попробуйте ещё раз.')
  expect(wrapper.get('button[type="button"]').attributes('disabled')).toBeUndefined()
})

const groupConversation = {
  ...favoritesConversation,
  id: 9,
  type: 'group',
  title: 'Команда',
} satisfies ConversationSummary

test('updates and resets group read receipts from list events without reloading open history', async () => {
  const streams = stubEventSource()
  const message = {
    id: 12, conversation_id: groupConversation.id, sender_user_id: 1, kind: 'sent',
    text: 'Привет группе!', created_at: '2026-12-15T10:00:00Z',
  } satisfies ConversationMessage
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockResolvedValueOnce(Response.json([{ ...groupConversation, group_max_read_message_id: message.id }]))
    .mockResolvedValueOnce(Response.json([groupConversation]))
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
    .mockResolvedValueOnce(Response.json([group]))
    .mockResolvedValueOnce(Response.json({ messages: [sent], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 1 }))
    .mockResolvedValueOnce(Response.json([anna]))
    .mockResolvedValueOnce(Response.json([group]))
    .mockResolvedValueOnce(Response.json([anna, petr]))
    .mockResolvedValueOnce(Response.json([group]))
    .mockResolvedValueOnce(Response.json([petr]))
    .mockResolvedValueOnce(Response.json([group]))
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(Response.json([group]))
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
    .mockResolvedValueOnce(Response.json([groupConversation, aliceConversation]))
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
    .mockResolvedValueOnce(Response.json([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ type: 'group', owner_user_id: 2 }))
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json([groupConversation]))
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
    .mockResolvedValueOnce(Response.json([groupConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json(details))
    .mockResolvedValueOnce(Response.json({ ...details, name: renamedGroup.title }))
    .mockResolvedValueOnce(Response.json([renamedGroup]))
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
    .mockResolvedValueOnce(Response.json([]))
    .mockReturnValueOnce(pendingResponse)
    .mockResolvedValueOnce(Response.json([groupConversation]))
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
  const fetchMock = vi.fn().mockResolvedValueOnce(Response.json([]))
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
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(new Response(null, { status }))
  vi.stubGlobal('fetch', fetchMock)
  const { form } = await fillGroupForm([groupInvitees[0]])

  await form.trigger('submit')
  await flushPromises()

  expect(form.get('[role="alert"]').text()).toBe(message)
  expect(form.get('input').element.value).toBe(' Команда ')
  expect(form.get('[aria-label="Выбранные пользователи"]').text()).toContain('boris')
})

function message(id: number, conversationId: number, text: string): ConversationMessage {
  return {
    id,
    conversation_id: conversationId,
    sender_user_id: 1,
    kind: 'sent',
    text,
    created_at: '2026-12-15T10:00:00Z',
  }
}

test('opens the selected conversation and shows the latest page in chronological order', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([aliceConversation]))
    .mockResolvedValueOnce(
      Response.json({
        messages: [message(12, 8, 'Второе сообщение'), message(11, 8, 'Первое сообщение')],
        next_cursor: 11,
      }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const conversation = wrapper.get('li button')
  await conversation.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenNthCalledWith(
    2,
    expect.objectContaining({
      method: 'GET',
      url: `${window.location.origin}/api/conversations/8/messages`,
    }),
  )
  expect(conversation.attributes('aria-current')).toBe('true')
  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('h2').text()).toBe('Алиса')
  expect(history.findAll('.message-text').map((item) => item.text())).toEqual([
    'Первое сообщение',
    'Второе сообщение',
  ])
})

test('preserves the open draft when returning to the list and reopening the same conversation', async () => {
  vi.stubGlobal('matchMedia', () => Object.assign(new EventTarget(), { matches: true }))
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([aliceConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const conversation = wrapper.get('li button')
  await conversation.trigger('click')
  await flushPromises()

  expect(wrapper.classes()).toContain('is-history-visible')
  const history = wrapper.getComponent(ConversationHistory)
  expect(history.props('isVisible')).toBe(true)
  await history.get('textarea').setValue('Черновик')
  await wrapper.get('button.conversation-back').trigger('click')

  expect(wrapper.classes()).not.toContain('is-history-visible')
  expect(history.props('isVisible')).toBe(false)
  await conversation.trigger('click')

  expect(wrapper.classes()).toContain('is-history-visible')
  expect(history.props('isVisible')).toBe(true)
  expect(wrapper.getComponent(ConversationHistory).get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test('cancels the previous history request when another conversation is selected', async () => {
  let finishFirstRequest: ((response: Response) => void) | undefined
  const firstRequest = new Promise<Response>((resolve) => {
    finishFirstRequest = resolve
  })
  const borisConversation = { ...aliceConversation, id: 9, title: 'Борис' }
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json([aliceConversation, borisConversation]))
    .mockReturnValueOnce(firstRequest)
    .mockResolvedValueOnce(
      Response.json({ messages: [message(13, 9, 'Сообщение от Бориса')], next_cursor: null }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const [alice, boris] = wrapper.findAll('li button')
  await alice.trigger('click')
  expect(wrapper.getComponent(ConversationHistory).get('[role="status"]').text()).toBe(
    'Загружаем сообщения…',
  )
  await boris.trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  finishFirstRequest?.(
    Response.json({ messages: [message(10, 8, 'Сообщение от Алисы')], next_cursor: null }),
  )
  await flushPromises()

  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('h2').text()).toBe('Борис')
  expect(history.findAll('.message-text').map((item) => item.text())).toEqual(['Сообщение от Бориса'])
})

test('allows retrying a failed history request and shows an empty conversation', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json([aliceConversation]))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()

  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('[role="alert"]').text()).toBe('Не удалось загрузить сообщения.')
  const retry = history.findAll('button').find((button) => button.text() === 'Повторить')
  expect(retry).toBeDefined()
  await retry?.trigger('click')
  await flushPromises()

  expect(history.get('[role="status"]').text()).toBe('В этой переписке пока нет сообщений.')
})
