import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'
import { stubEventSource } from '../../test/stubEventSource'
import { setupListTests, mountList, aliceConversation, favoritesConversation, groupConversation, message } from './listTestSupport'

setupListTests()

const imageFile = { id: 21, filename: 'photo.png', size: 128, mime_type: 'image/png', metadata: { image_width: 256, image_height: 128 } }
const pdfFile = { id: 22, filename: 'Отчёт за месяц.pdf', size: 1536, mime_type: 'application/pdf', metadata: {} }
const docxFile = { ...pdfFile, id: 23, filename: 'Договор.docx', mime_type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' }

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

test.each([
  { file: pdfFile, label: 'PDF' },
  { file: docxFile, label: 'DOCX' },
])('shows $label previews with and without captions in all conversation types', async ({ file, label }) => {
  const direct = { ...aliceConversation, last_message: { ...message(12, 8, ''), file }, peer_last_read_message_id: 12 }
  const group = { ...groupConversation, last_message: { ...message(13, 9, 'Договор'), sender_user_id: 2, file }, has_unread: true }
  const personal = { ...favoritesConversation, last_message: { ...message(14, 6, 'На память'), file, edited_at: '2026-12-15T10:05:00Z' } }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([direct, group, personal])))

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.findAll('.conversation-preview').map((item) => item.text())).toEqual([`${label}: ${file.filename}`, `${label}: Договор`, `${label}: На память`])
  expect(wrapper.get('#conversation-receipt-8').attributes('aria-label')).toBe('Прочитано')
  expect(wrapper.get('#conversation-unread-9').text()).toBe('Непрочитано')
  expect(wrapper.get('#conversation-edited-6').text()).toBe('изменено')
  expect(wrapper.find('.conversation-list .message-document').exists()).toBe(false)
})

test('preserves the caption of an unsupported file in a conversation preview', async () => {
  const unknown = { ...pdfFile, filename: 'note.txt', mime_type: 'text/plain' }
  const direct = { ...aliceConversation, last_message: { ...message(12, 8, 'Подпись'), file: unknown } }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([direct])))

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe('Подпись')
})

test.each([
  { file: imageFile, label: 'Фото', withoutCaption: 'Фото' },
  { file: pdfFile, label: 'PDF', withoutCaption: `PDF: ${pdfFile.filename}` },
  { file: docxFile, label: 'DOCX', withoutCaption: `DOCX: ${docxFile.filename}` },
])('refreshes a $label preview on caption editing, reconnect and deletion', async ({ file, label, withoutCaption }) => {
  const streams = stubEventSource()
  const earlier = message(11, 8, 'Предыдущее сообщение')
  const withFile = { ...message(12, 8, 'Исходная подпись'), file }
  const edited = { ...withFile, text: 'Новая подпись', edited_at: '2026-12-15T10:05:00Z' }
  const cleared = { ...edited, text: '', edited_at: '2026-12-15T10:10:00Z' }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: withFile }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: edited }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: cleared }]))
    .mockResolvedValueOnce(Response.json([{ ...aliceConversation, last_message: earlier }]))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(`${label}: Исходная подпись`)

  streams[0].dispatchEvent(new Event('conversations_changed'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(`${label}: Новая подпись`)
  expect(wrapper.get('#conversation-edited-8').text()).toBe('изменено')

  streams[0].dispatchEvent(new Event('open'))
  await flushPromises()
  expect(wrapper.get('.conversation-preview').text()).toBe(withoutCaption)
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
