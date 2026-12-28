// @vitest-environment node

import { expect, test } from 'vitest'
import { getMessagesForDisplay } from './messageDisplay'
import type { ConversationMessage } from './messagesApi'

const options = { conversationType: 'direct' as const, currentUserId: 1, currentUsername: 'alice' }
const createdAt = new Date(2026, 11, 15, 10).toISOString()

function message(id: number, overrides: Partial<ConversationMessage> = {}): ConversationMessage {
  return { id, conversation_id: 8, sender_user_id: 1, kind: 'sent', text: 'Текст', created_at: createdAt, ...overrides }
}

test('returns no display rows for an empty history', () => {
  expect(getMessagesForDisplay([], options)).toEqual([])
})

test.each(['direct', 'group'] as const)('groups consecutive messages and shows each author once in %s history', (conversationType) => {
  const messages = [
    message(1),
    message(2, { sender_username: 'alice' }),
    message(3, { sender_user_id: 2 }),
    message(4, { sender_user_id: 2, sender_username: 'boris' }),
    message(5, { sender_user_id: 2, sender_username: 'boris' }),
    message(6, { sender_user_id: 2, sender_username: 'boris', kind: 'joined_by_link' }),
    message(7, { sender_user_id: 2, sender_username: 'boris' }),
  ]
  const rows = getMessagesForDisplay(messages, { ...options, conversationType })

  expect(rows.map((row) => row.author)).toEqual(['alice', undefined, undefined, 'boris', undefined, undefined, 'boris'])
  expect(rows.map((row) => row.continuesSeries)).toEqual([false, true, false, true, true, false, false])
  expect(rows.map((row) => row.hasNextInSeries)).toEqual([true, false, true, true, false, false, false])
  expect(rows.map((row) => row.startsDay)).toEqual([true, false, false, false, false, false, false])
  rows.forEach((row, index) => expect(row.message).toBe(messages[index]))
})

test('breaks a series at local midnight and at unread and new message boundaries', () => {
  const beforeMidnight = new Date(2026, 11, 15, 23, 59).toISOString()
  const afterMidnight = new Date(2026, 11, 16, 0, 1).toISOString()
  const messages = [
    message(1, { created_at: beforeMidnight }),
    ...[2, 3, 4, 5].map((id) => message(id, { created_at: afterMidnight })),
  ]
  const rows = getMessagesForDisplay(messages, { ...options, firstUnreadId: 3, firstNewId: 4 })

  expect(rows.map((row) => row.day)).toEqual(['2026-12-15', '2026-12-16', '2026-12-16', '2026-12-16', '2026-12-16'])
  expect(rows.map((row) => row.date.toISOString())).toEqual(messages.map((item) => item.created_at))
  expect(rows.map((row) => row.startsDay)).toEqual([true, true, false, false, false])
  expect(rows.map((row) => row.startsUnreadMessages)).toEqual([false, false, true, false, false])
  expect(rows.map((row) => row.startsNewMessages)).toEqual([false, false, false, true, false])
  expect(rows.map((row) => row.continuesSeries)).toEqual([false, false, false, false, true])
  expect(rows.map((row) => row.hasNextInSeries)).toEqual([false, false, false, true, false])
  expect(rows.map((row) => row.author)).toEqual(['alice', 'alice', 'alice', 'alice', undefined])
})

test('keeps saved messages independent without author labels', () => {
  const messages = [message(1), message(2, { sender_username: 'alice' })]
  const rows = getMessagesForDisplay(messages, { ...options, conversationType: 'personal' })

  expect(rows.map((row) => row.author)).toEqual([undefined, undefined])
  expect(rows.map((row) => row.continuesSeries)).toEqual([false, false])
  expect(rows.map((row) => row.hasNextInSeries)).toEqual([false, false])
  expect(rows.map((row) => row.startsDay)).toEqual([true, false])
})

test('includes an image without a caption in the author series', () => {
  const image = message(2, {
    text: '',
    file: { id: 21, filename: 'photo.png', size: 128, mime_type: 'image/png', metadata: { image_width: 256, image_height: 128 } },
  })
  const rows = getMessagesForDisplay([message(1), image, message(3)], options)

  expect(rows.map((row) => row.author)).toEqual(['alice', undefined, undefined])
  expect(rows.map((row) => row.continuesSeries)).toEqual([false, true, true])
  expect(rows.map((row) => row.hasNextInSeries)).toEqual([true, true, false])
  expect(rows[1].message).toBe(image)
  expect(rows[1].message.file).toBe(image.file)
})
