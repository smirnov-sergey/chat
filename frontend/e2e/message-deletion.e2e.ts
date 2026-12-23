import { randomBytes } from 'node:crypto'
import { expect, test, type Locator } from '@playwright/test'
import type { NotificationPage } from '../src/api/notifications'
import { registerUser, sendMessage } from './support/chat'
import { createConversationStreamProxy } from './support/conversation-stream-proxy'

function messageIn(conversation: Locator, text: string) {
  return conversation.getByRole('region', { name: 'История сообщений' })
    .getByRole('listitem').filter({ hasText: text })
}

async function deleteMessage(conversation: Locator, text: string, scope?: 'У себя' | 'У всех') {
  await messageIn(conversation, text).getByRole('button', { name: 'Удалить сообщение' }).click()
  const dialog = conversation.getByRole('dialog', { name: 'Удалить сообщение?' })
  await expect(dialog).toBeVisible()
  if (scope) {
    await dialog.getByRole('radio', { name: scope, exact: true }).check()
  }
  await dialog.getByRole('button', { name: 'Удалить', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(messageIn(conversation, text)).toHaveCount(0)
}

test('deletes direct messages for self and for everyone, including live search and reconnect', async ({
  page: alice,
  browser,
  baseURL,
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
    await alice.getByText('Новый диалог', { exact: true }).click()
    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог', exact: true }).click()

    const aliceRow = alice.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: 'Борис', exact: true })
    const borisRow = boris.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: 'Алиса', exact: true })
    await aliceRow.click()
    await borisRow.click()
    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    const retained = 'Сообщение без удаления'
    const self = 'Сообщение только у собеседника'
    const all = 'Удаление из результатов поиска'
    const missed = 'Удаление во время разрыва'
    await sendMessage(aliceHistory, retained)
    await sendMessage(aliceHistory, self)
    await expect(messageIn(borisHistory, self)).toBeVisible()
    await expect(messageIn(borisHistory, self).getByRole('button', { name: 'Удалить сообщение' })).toHaveCount(0)

    await deleteMessage(aliceHistory, self, 'У себя')
    await expect(aliceRow.getByText(retained, { exact: true })).toBeVisible()
    await expect(borisRow.getByText(self, { exact: true })).toBeVisible()
    await expect(messageIn(borisHistory, self)).toBeVisible()
    await alice.reload()
    await aliceRow.click()
    await expect(messageIn(aliceHistory, retained)).toBeVisible()
    await expect(messageIn(aliceHistory, self)).toHaveCount(0)

    await sendMessage(aliceHistory, all)
    await expect(messageIn(borisHistory, all)).toBeVisible()
    await borisHistory.getByRole('button', { name: 'Поиск', exact: true }).click()
    const search = borisHistory.getByRole('region', { name: 'Поиск сообщений', exact: true })
    await search.getByLabel('Текст сообщения', { exact: true }).fill('результатов поиска')
    await search.getByRole('button', { name: 'Найти', exact: true }).click()
    await expect(search.locator('.search-result-button')).toContainText(all)

    await deleteMessage(aliceHistory, all, 'У всех')
    await expect(search.getByText('Сообщения не найдены.', { exact: true })).toBeVisible()
    await expect(borisRow.getByText(self, { exact: true })).toBeVisible()
    await borisHistory.getByRole('button', { name: 'Закрыть поиск', exact: true }).click()
    await expect(messageIn(borisHistory, all)).toHaveCount(0)
    await expect(messageIn(borisHistory, self)).toBeVisible()

    await sendMessage(aliceHistory, missed)
    await expect(messageIn(borisHistory, missed)).toBeVisible()
    const composer = borisHistory.getByRole('textbox', { name: 'Сообщение' })
    await composer.fill('Черновик во время удаления')
    proxy.pause()
    await deleteMessage(aliceHistory, missed, 'У всех')
    await expect(borisRow.getByText(self, { exact: true })).toBeVisible()
    await expect(messageIn(borisHistory, missed)).toBeVisible()
    const reconnected = boris.waitForResponse((response) => response.ok() &&
      /^\/api\/conversations\/\d+\/events$/.test(new URL(response.url()).pathname))
    proxy.resume()
    await reconnected
    await expect(messageIn(borisHistory, missed)).toHaveCount(0)
    await expect(messageIn(borisHistory, self)).toBeVisible()
    await expect(composer).toHaveValue('Черновик во время удаления')

    await boris.reload()
    await borisRow.click()
    await expect(messageIn(borisHistory, self)).toBeVisible()
    await expect(messageIn(borisHistory, all)).toHaveCount(0)
    await expect(messageIn(borisHistory, missed)).toHaveCount(0)
  } finally {
    await borisContext.close().finally(() => proxy.close())
  }
})

test('removes a mention notification from the open panel when a group message is deleted for everyone', async ({
  page: owner,
  browser,
  baseURL,
}) => {
  test.setTimeout(60_000)
  const suffix = randomBytes(8).toString('hex')
  const memberUsername = `boris_${suffix}`
  const groupName = 'Удаление в группе'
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
    await member.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true }).click()
    const memberHistory = member.getByRole('region', { name: groupName, exact: true })
    const retained = 'Группа продолжает переписку'
    const mention = `Привет, @${memberUsername}`
    await sendMessage(ownerHistory, retained)
    await sendMessage(ownerHistory, mention)
    await expect(messageIn(memberHistory, mention)).toBeVisible()

    // The mention worker delivers notifications asynchronously.
    await expect.poll(async () => {
      const response = await member.request.get('/api/notifications')
      expect(response.ok()).toBe(true)
      const page: NotificationPage = await response.json()
      return page.notifications.some((notification) => notification.kind === 'user_mention')
    }, { timeout: 15_000 }).toBe(true)
    await member.getByRole('button', { name: 'Уведомления', exact: true }).click()
    const notifications = member.getByRole('region', { name: 'Уведомления', exact: true })
    const mentionNotification = notifications.getByText('Вас упомянули в сообщении', { exact: true })
    await expect(mentionNotification).toBeVisible()

    await deleteMessage(ownerHistory, mention, 'У всех')
    await expect(mentionNotification).toHaveCount(0)
    await expect(messageIn(memberHistory, mention)).toHaveCount(0)
    await expect(messageIn(memberHistory, retained)).toBeVisible()
    await expect(notifications).toBeVisible()
  } finally {
    await memberContext.close()
  }
})

test('cancels and confirms deletion in saved messages on a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 800 })
  await registerUser(page, `saved_${randomBytes(8).toString('hex')}`, 'Алиса')
  await page.getByRole('button', { name: 'Открыть «Избранное»', exact: true }).click()
  const conversation = page.getByRole('region', { name: 'Избранное', exact: true })
  const text = 'Личная заметка для удаления'
  await sendMessage(conversation, text)
  const button = messageIn(conversation, text).getByRole('button', { name: 'Удалить сообщение' })
  await button.click()
  const dialog = conversation.getByRole('dialog', { name: 'Удалить сообщение?' })
  await expect(dialog.getByRole('radio')).toHaveCount(0)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
  await dialog.getByRole('button', { name: 'Отмена', exact: true }).click()
  await expect(button).toBeFocused()
  await expect(messageIn(conversation, text)).toBeVisible()

  await deleteMessage(conversation, text)
  await page.reload()
  await page.getByRole('button', { name: 'Избранное', exact: true }).click()
  await expect(conversation.getByText('В этой переписке пока нет сообщений.', { exact: true })).toBeVisible()
})
