import { randomBytes, randomUUID } from 'node:crypto'
import { expect, test, type Locator } from '@playwright/test'
import type { ConversationMessage, ConversationMessagePage } from '../src/modules/conversations/messagesApi'
import { registerUser, sendMessage } from './support/chat'
import { createConversationStreamProxy } from './support/conversation-stream-proxy'

function messageIn(conversation: Locator, text: string) {
  return conversation.getByRole('region', { name: 'История сообщений' })
    .getByRole('listitem').filter({ hasText: text })
}

async function editMessage(conversation: Locator, original: string, text: string) {
  const message = messageIn(conversation, original)
  const id = await message.getAttribute('data-message-id')
  const createdAt = await message.locator('time').getAttribute('datetime')
  await message.getByRole('button', { name: 'Редактировать сообщение', exact: true }).click()
  const dialog = conversation.getByRole('dialog', { name: 'Редактировать сообщение', exact: true })
  const field = dialog.getByLabel('Текст сообщения', { exact: true })
  await expect(field).toHaveValue(original)
  await field.fill(text)
  await dialog.getByRole('button', { name: 'Сохранить', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  const edited = conversation.locator(`[data-message-id="${id}"]`)
  await expect(edited.locator('.message-text')).toHaveText(text)
  await expect(edited.locator('.message-edited-indicator')).toHaveText('изменено')
  await expect(edited.locator('time')).toHaveAttribute('datetime', createdAt!)
  await expect(edited.getByRole('button', { name: 'Редактировать сообщение', exact: true })).toBeFocused()
}

test('synchronizes edits in a direct conversation, search, preview and after reconnecting', async ({
  page: alice, browser, baseURL,
}) => {
  test.setTimeout(60_000)
  if (!baseURL) {
    throw new Error('The browser scenario requires a base URL')
  }
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const proxy = await createConversationStreamProxy(baseURL)
  const borisContext = await browser.newContext({ baseURL: proxy.url, viewport: { width: 1280, height: 800 } })
    .catch(async (error) => {
      await proxy.close()
      throw error
    })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, `alice_${suffix}`, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')
    const created = await alice.request.post('/api/conversations/direct', { data: { recipient_username: borisUsername } })
    expect(created.status()).toBe(200)
    const { id: conversationId }: { id: number } = await created.json()
    const aliceRow = alice.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: 'Борис', exact: true })
    const borisRow = boris.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: 'Алиса', exact: true })
    await aliceRow.click()
    await borisRow.click()
    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    const first = 'Метка поиска — первый текст'
    const last = 'Обычный текст без совпадений'
    const matchingEdit = 'Метка поиска — новое совпадение'
    const nonmatchingEdit = 'Первый текст исправлен.\nДобавлена дополнительная строка.\nЕщё одна строка.'
    const missedEdit = 'Последний текст изменён во время разрыва'
    await sendMessage(aliceHistory, first)
    for (let index = 1; index <= 16; index++) {
      const response = await alice.request.post(`/api/conversations/${conversationId}/messages`, {
        data: {
          text: `Промежуточное сообщение ${String(index).padStart(2, '0')}\nВторая строка сообщения\nТретья строка сообщения`,
          client_message_id: randomUUID(),
        },
      })
      expect(response.status()).toBe(201)
    }
    await sendMessage(aliceHistory, last)
    const received = messageIn(borisHistory, last)
    await expect(received).toBeVisible()
    await expect(received.getByRole('button', { name: 'Редактировать сообщение', exact: true })).toHaveCount(0)
    const lastId = await received.getAttribute('data-message-id')
    const createdAt = await received.locator('time').getAttribute('datetime')
    const receipt = aliceHistory.locator(`[data-message-id="${lastId}"] .message-read-receipt`)
    await expect(receipt).toHaveAttribute('aria-label', 'Прочитано')

    const aliceComposer = aliceHistory.getByRole('textbox', { name: 'Сообщение' })
    const borisComposer = borisHistory.getByRole('textbox', { name: 'Сообщение' })
    await aliceComposer.fill('Черновик автора')
    await borisComposer.fill('Черновик получателя')
    const scrollAnchor = messageIn(borisHistory, 'Промежуточное сообщение 06')
    const scrollOffset = await scrollAnchor.evaluate((element) => {
      const body = element.closest<HTMLElement>('.history-body')!
      body.scrollTop += element.getBoundingClientRect().top - body.getBoundingClientRect().top + 2
      return element.getBoundingClientRect().top - body.getBoundingClientRect().top
    })
    await expect(borisHistory.getByRole('button', { name: 'К последним сообщениям' })).toBeVisible()
    await borisHistory.getByRole('button', { name: 'Поиск', exact: true }).click()
    const search = borisHistory.getByRole('region', { name: 'Поиск сообщений', exact: true })
    const searchField = search.getByLabel('Текст сообщения', { exact: true })
    await searchField.fill('метка поиска')
    await search.getByRole('button', { name: 'Найти', exact: true }).click()
    const results = search.locator('.search-result-button')
    await expect(results).toHaveCount(1)
    await expect(results.first()).toContainText(first)

    await editMessage(aliceHistory, last, matchingEdit)
    await expect(aliceRow.locator('.conversation-preview')).toHaveText(matchingEdit)
    await expect(borisRow.locator('.conversation-preview')).toHaveText(matchingEdit)
    await expect(borisRow.locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(results).toHaveCount(2)
    const newResult = results.filter({ hasText: matchingEdit })
    await expect(newResult.locator('mark')).toHaveText('Метка поиска')
    await expect(newResult.locator('.message-edited-indicator')).toHaveText('изменено')

    await results.filter({ hasText: first }).click()
    const selected = search.locator('.context-message-selected')
    const selectedId = await selected.getAttribute('data-context-message-id')
    await expect(selected).toBeFocused()
    await editMessage(aliceHistory, first, nonmatchingEdit)
    await expect(selected).toHaveAttribute('data-context-message-id', selectedId!)
    await expect(selected.locator('p')).toHaveText(nonmatchingEdit)
    await expect(selected.locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(selected).toBeFocused()
    await search.getByRole('button', { name: 'К результатам', exact: true }).click()
    await expect(results).toHaveCount(1)
    await expect(results.first()).toContainText(matchingEdit)
    await expect(searchField).toBeFocused()
    await borisHistory.getByRole('button', { name: 'Закрыть поиск', exact: true }).click()
    await expect(borisHistory.locator(`[data-message-id="${selectedId}"] .message-text`)).toHaveText(nonmatchingEdit)
    await expect(borisComposer).toHaveValue('Черновик получателя')
    await expect(aliceComposer).toHaveValue('Черновик автора')
    await expect(receipt).toHaveAttribute('aria-label', 'Прочитано')
    await expect.poll(() => scrollAnchor.evaluate((element, expectedOffset) => {
      const body = element.closest<HTMLElement>('.history-body')!
      return Math.abs(element.getBoundingClientRect().top - body.getBoundingClientRect().top - expectedOffset)
    }, scrollOffset)).toBeLessThanOrEqual(2)

    proxy.pause()
    await editMessage(aliceHistory, matchingEdit, missedEdit)
    await expect(borisRow.locator('.conversation-preview')).toHaveText(missedEdit)
    await expect(messageIn(borisHistory, matchingEdit)).toBeVisible()
    const reconnected = boris.waitForResponse((response) => response.ok() &&
      new URL(response.url()).pathname === `/api/conversations/${conversationId}/events`)
    proxy.resume()
    await reconnected
    const updated = borisHistory.locator(`[data-message-id="${lastId}"]`)
    await expect(updated.locator('.message-text')).toHaveText(missedEdit)
    await expect(updated.locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(updated.locator('time')).toHaveAttribute('datetime', createdAt!)
    await expect(borisComposer).toHaveValue('Черновик получателя')

    await boris.reload()
    await borisRow.click()
    await expect(updated.locator('.message-text')).toHaveText(missedEdit)
    await expect(updated.locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(borisRow.locator('.message-edited-indicator')).toHaveText('изменено')
  } finally {
    await borisContext.close().finally(() => proxy.close())
  }
})

test('updates group mention notifications in an already open panel after editing', async ({
  page: owner, browser, baseURL,
}) => {
  test.setTimeout(60_000)
  const suffix = randomBytes(8).toString('hex')
  const memberUsername = `boris_${suffix}`
  const groupName = 'Редактирование в группе'
  const memberContext = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } })

  try {
    const member = await memberContext.newPage()
    await registerUser(owner, `alice_${suffix}`, 'Алиса')
    await registerUser(member, memberUsername, 'Борис')
    await owner.getByText('Новая группа', { exact: true }).click()
    const form = owner.getByRole('form', { name: 'Новая группа', exact: true })
    await form.getByLabel('Название группы').fill(groupName)
    await form.getByLabel('Имена пользователей для приглашения').fill(memberUsername)
    await form.getByRole('option').getByText(memberUsername, { exact: true }).click()
    await form.getByRole('button', { name: 'Создать группу' }).click()
    const ownerHistory = owner.getByRole('region', { name: groupName, exact: true })
    await expect(ownerHistory).toBeVisible()

    await member.reload()
    const invitation = member.getByRole('button', { name: `Принять приглашение в «${groupName}»`, exact: true })
    await invitation.click()
    await expect(invitation).toHaveCount(0)
    const row = member.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
    await row.click()
    const memberHistory = member.getByRole('region', { name: groupName, exact: true })
    await member.getByRole('button', { name: 'Уведомления', exact: true }).click()
    const notifications = member.getByRole('region', { name: 'Уведомления', exact: true })
    const mentionNotification = notifications.getByRole('listitem').filter({ hasText: 'Вас упомянули в сообщении' })
    await expect(notifications).toBeVisible()
    await expect(mentionNotification).toHaveCount(0)

    const original = 'Уведомление появится после изменения'
    const mention = `Привет, @${memberUsername}`
    const retainedMention = `Ещё раз привет, @${memberUsername}`
    const removed = 'Упоминание больше не нужно'
    const addedAgain = `Новое упоминание @${memberUsername}`
    await sendMessage(ownerHistory, original)
    await expect(messageIn(memberHistory, original)).toBeVisible()
    await editMessage(ownerHistory, original, mention)
    await expect(messageIn(memberHistory, mention).locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(row.locator('.conversation-preview')).toHaveText(mention)
    // The worker is asynchronous; the panel is already open when the notification is created.
    await expect(mentionNotification).toBeVisible({ timeout: 15_000 })
    await mentionNotification.getByRole('button', { name: 'Отметить прочитанным', exact: true }).click()
    await expect(mentionNotification.locator('.notification-state')).toHaveText('Прочитано')

    const refreshed = member.waitForResponse((response) => response.ok() &&
      response.request().method() === 'GET' && new URL(response.url()).pathname === '/api/notifications')
    await editMessage(ownerHistory, mention, retainedMention)
    await refreshed
    await expect(messageIn(memberHistory, retainedMention)).toBeVisible()
    await expect(mentionNotification).toHaveCount(1)
    await expect(mentionNotification.locator('.notification-state')).toHaveText('Прочитано')

    await editMessage(ownerHistory, retainedMention, removed)
    await expect(mentionNotification).toHaveCount(0)
    await expect(messageIn(memberHistory, removed)).toBeVisible()
    await expect(row.locator('.conversation-preview')).toHaveText(removed)

    await editMessage(ownerHistory, removed, addedAgain)
    await expect(mentionNotification).toHaveCount(1, { timeout: 15_000 })
    await expect(mentionNotification.locator('.notification-state')).toHaveText('Непрочитано')
    await expect(messageIn(memberHistory, addedAgain).locator('.message-edited-indicator')).toHaveText('изменено')
    await expect(notifications).toBeVisible()
  } finally {
    await memberContext.close()
  }
})

test('recovers the original send after its saved message was edited', async ({ page }) => {
  await registerUser(page, `saved_${randomBytes(8).toString('hex')}`, 'Алиса')
  // Keep history catch-up explicit while all message requests use the real API.
  await page.route(/\/api\/conversations\/\d+\/events$/, (route) => route.fulfill({ status: 204 }))
  await page.getByRole('button', { name: 'Открыть «Избранное»', exact: true }).click()
  const conversation = page.getByRole('region', { name: 'Избранное', exact: true })
  const original = 'Первоначальная отправка'
  const revised = 'Отправленное сообщение исправлено'
  const newDraft = 'Новый черновик'
  const attempts: { text: string; client_message_id: string }[] = []
  let saved: ConversationMessage | undefined
  await page.route((url) => /^\/api\/conversations\/\d+\/messages$/.test(url.pathname), async (route) => {
    if (route.request().method() !== 'POST') return route.fallback()
    attempts.push(route.request().postDataJSON())
    const response = await route.fetch()
    expect(response.status()).toBe(201)
    if (attempts.length === 1) {
      saved = await response.json()
      await route.abort()
    } else {
      await route.fulfill({ response })
    }
  })

  const composer = conversation.getByRole('textbox', { name: 'Сообщение' })
  await composer.fill(original)
  await conversation.getByRole('button', { name: 'Отправить', exact: true }).click()
  const error = conversation.getByText('Не удалось подтвердить отправку. Перед повтором обновите историю.', { exact: true })
  await expect(error).toBeVisible()
  if (!saved) {
    throw new Error('Expected the original send to be saved')
  }
  const edited = await page.request.patch(`/api/conversations/${saved.conversation_id}/messages/${saved.id}`, {
    data: { text: revised },
  })
  expect(edited.status()).toBe(200)
  await composer.fill(newDraft)
  await conversation.getByRole('button', { name: 'Обновить историю', exact: true }).click()
  await expect.poll(() => attempts.length).toBe(2)
  await expect(composer).toBeEnabled()
  await expect(error).toHaveCount(0)
  const message = conversation.locator(`[data-message-id="${saved.id}"]`)
  await expect(message.locator('.message-text')).toHaveText(revised)
  await expect(message.locator('.message-edited-indicator')).toHaveText('изменено')
  await expect(composer).toHaveValue(newDraft)
  expect(attempts[1]).toEqual(attempts[0])
  const response = await page.request.get(`/api/conversations/${saved.conversation_id}/messages`)
  expect(response.ok()).toBe(true)
  const history: ConversationMessagePage = await response.json()
  expect(history.messages).toEqual([expect.objectContaining({
    id: saved.id, client_message_id: saved.client_message_id, text: revised, edited_at: expect.any(String),
  })])
})

test('edits saved messages on a 320 px screen using the keyboard', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 800 })
  await registerUser(page, `saved_${randomBytes(8).toString('hex')}`, 'Алиса')
  await page.getByRole('button', { name: 'Открыть «Избранное»', exact: true }).click()
  const conversation = page.getByRole('region', { name: 'Избранное', exact: true })
  const original = 'Личная заметка'
  const revised = 'Личная заметка исправлена'
  await sendMessage(conversation, original)
  const id = await messageIn(conversation, original).getAttribute('data-message-id')
  const message = conversation.locator(`[data-message-id="${id}"]`)
  const button = message.getByRole('button', { name: 'Редактировать сообщение', exact: true })
  const composer = conversation.getByRole('textbox', { name: 'Сообщение' })
  await composer.fill('Незавершённая заметка')

  await button.focus()
  await page.keyboard.press('Enter')
  const dialog = conversation.getByRole('dialog', { name: 'Редактировать сообщение', exact: true })
  const field = dialog.getByRole('textbox', { name: 'Текст сообщения', exact: true })
  const save = dialog.getByRole('button', { name: 'Сохранить', exact: true })
  await expect(field).toBeFocused()
  await expect(field).toHaveValue(original)
  await expect(save).toBeDisabled()
  await field.fill('   ')
  await expect(save).toBeDisabled()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await field.fill('Несохранённые изменения')
  await expect(dialog).toBeInViewport()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(button).toBeFocused()
  await expect(message.locator('.message-text')).toHaveText(original)

  await page.keyboard.press('Enter')
  await expect(field).toHaveValue(original)
  await field.fill(revised)
  await page.keyboard.press('Tab')
  await expect(dialog.getByRole('button', { name: 'Отмена', exact: true })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(save).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog).toHaveCount(0)
  await expect(button).toBeFocused()
  await expect(message.locator('.message-text')).toHaveText(revised)
  await expect(message.locator('.message-edited-indicator')).toHaveText('изменено')
  await expect(composer).toHaveValue('Незавершённая заметка')
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)

  await conversation.getByRole('button', { name: 'К списку переписок', exact: true }).click()
  const row = page.getByRole('button', { name: 'Избранное', exact: true })
  await expect(row.locator('.conversation-preview')).toHaveText(revised)
  await expect(row.locator('.message-edited-indicator')).toHaveText('изменено')
  await page.reload()
  await row.click()
  await expect(message.locator('.message-text')).toHaveText(revised)
  await expect(message.locator('.message-edited-indicator')).toHaveText('изменено')
})
