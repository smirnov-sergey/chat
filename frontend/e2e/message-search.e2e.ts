import { randomBytes, randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import type { ConversationMessage } from '../src/modules/conversations/messagesApi'
import { narrowViewport, registerUser, sendMessage } from './support/chat'

async function postMessage(page: Page, conversationId: number, text: string): Promise<ConversationMessage> {
  const response = await page.request.post(`/api/conversations/${conversationId}/messages`, {
    data: { text, client_message_id: randomUUID() },
  })
  expect(response.status()).toBe(201)
  return response.json()
}

test('searches and opens older messages while preserving live conversation history', async ({ page: alice, browser, baseURL }) => {
  test.setTimeout(60_000)
  const suffix = randomBytes(8).toString('hex')
  const aliceUsername = `alice_${suffix}`
  const borisUsername = `boris_${suffix}`
  const borisContext = await browser.newContext({ baseURL })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, aliceUsername, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')

    const created = await alice.request.post('/api/conversations/direct', { data: { recipient_username: borisUsername } })
    expect(created.status()).toBe(200)
    const { id: conversationId }: { id: number } = await created.json()
    const oldestText = 'ПоискЧат — первое сообщение'
    const oldest = await postMessage(alice, conversationId, oldestText)
    const neighbor = await postMessage(alice, conversationId, 'Соседнее сообщение')
    for (let index = 2; index <= 52; index++) {
      await postMessage(alice, conversationId, `ПоискЧат — сообщение ${index}`)
    }

    const row = alice.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: 'Борис', exact: true })
    await row.click()
    const conversation = alice.getByRole('region', { name: 'Борис', exact: true })
    const history = conversation.getByRole('region', { name: 'История сообщений', exact: true })
    await expect(history.getByText('ПоискЧат — сообщение 52', { exact: true })).toBeVisible()
    await expect(history.getByText(oldestText, { exact: true })).toHaveCount(0)
    await history.evaluate((element) => { element.scrollTop = 100 })
    await expect(conversation.getByRole('button', { name: 'К последним сообщениям' })).toBeVisible()
    const scrollTop = await history.evaluate((element) => element.scrollTop)
    const composer = conversation.getByRole('textbox', { name: 'Сообщение' })
    await composer.fill('Черновик во время поиска')

    await conversation.getByRole('button', { name: 'Поиск', exact: true }).click()
    const search = conversation.getByRole('region', { name: 'Поиск сообщений', exact: true })
    const field = search.getByLabel('Текст сообщения', { exact: true })
    await expect(field).toBeFocused()
    await expect(history).toBeHidden()
    await expect(composer).toBeHidden()
    let searchRequests = 0
    alice.on('request', (request) => {
      if (new URL(request.url()).pathname === `/api/conversations/${conversationId}/messages/search`) {
        searchRequests++
      }
    })
    await field.fill('да')
    await field.press('Enter')
    await expect(search.getByRole('alert')).toHaveText('Введите от 3 до 100 символов для поиска.')
    await field.fill('  пОиСкЧат  ')
    expect(searchRequests).toBe(0)
    await field.press('Enter')

    const results = search.locator('.search-result-button')
    await expect(results).toHaveCount(50)
    await expect(results.first().locator('.search-result-author')).toHaveText(aliceUsername)
    await expect(results.first().locator('mark')).toHaveText('ПоискЧат')
    await expect(results.filter({ hasText: oldestText })).toHaveCount(0)
    await search.getByRole('button', { name: 'Загрузить ещё', exact: true }).click()
    await expect(results).toHaveCount(52)
    await expect(search.getByRole('button', { name: 'Загрузить ещё', exact: true })).toHaveCount(0)
    expect(searchRequests).toBe(2)

    const oldestResult = search.locator(`[data-search-result-id="${oldest.id}"]`)
    await oldestResult.click()
    const context = search.getByRole('region', { name: 'Фрагмент истории', exact: true })
    const selected = context.locator('.context-message-selected')
    await expect(selected).toHaveAttribute('data-context-message-id', String(oldest.id))
    await expect(selected).toBeInViewport()
    await expect(context.locator(`[data-context-message-id="${neighbor.id}"]`)).toHaveText(/Соседнее сообщение/)
    await expect(history).toBeHidden()

    const incomingText = 'Новое входящее во время поиска'
    const live = alice.waitForResponse((response) => response.ok() && response.request().method() === 'GET' &&
      new URL(response.url()).pathname === `/api/conversations/${conversationId}/messages` &&
      new URL(response.url()).searchParams.has('after_id'))
    const incoming = await postMessage(boris, conversationId, incomingText)
    await (await live).finished()
    await expect(conversation.locator('.history-body .message-text').filter({ hasText: incomingText })).toHaveCount(1)
    const list = await alice.request.get('/api/conversations')
    expect(list.ok()).toBe(true)
    expect((await list.json()).conversations).toContainEqual(expect.objectContaining({ id: conversationId, first_unread_message_id: incoming.id }))

    await search.getByRole('button', { name: 'К результатам', exact: true }).click()
    await expect(results).toHaveCount(52)
    await expect(oldestResult).toBeFocused()
    await conversation.getByRole('button', { name: 'Закрыть поиск', exact: true }).click()
    await expect(history).toBeVisible()
    await expect(composer).toHaveValue('Черновик во время поиска')
    await expect.poll(() => history.evaluate((element) => element.scrollTop)).toBe(scrollTop)
    await expect(history.getByText(oldestText, { exact: true })).toHaveCount(0)
    await conversation.getByRole('button', { name: 'К последним сообщениям' }).click()
    await expect(history.getByText(incomingText, { exact: true })).toBeInViewport()
  } finally {
    await borisContext.close()
  }
})

test('searches saved messages and navigates to a result on a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: narrowViewport.height })
  const username = `saved_${randomBytes(8).toString('hex')}`
  const note = 'Заметка для поиска 100%_'
  await registerUser(page, username, 'Алиса')
  await page.getByRole('button', { name: 'Открыть «Избранное»', exact: true }).click()
  const conversation = page.getByRole('region', { name: 'Избранное', exact: true })
  await sendMessage(conversation, note)
  await sendMessage(conversation, 'Заметка без совпадений')

  await conversation.getByRole('button', { name: 'Поиск', exact: true }).click()
  const search = conversation.getByRole('region', { name: 'Поиск сообщений', exact: true })
  const field = search.getByLabel('Текст сообщения', { exact: true })
  await field.fill('100%_')
  await search.getByRole('button', { name: 'Найти', exact: true }).click()
  const result = search.locator('.search-result-button')
  await expect(result).toHaveCount(1)
  await expect(result.locator('mark')).toHaveText('100%_')
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)

  await result.focus()
  await page.keyboard.press('Enter')
  const context = search.getByRole('region', { name: 'Фрагмент истории', exact: true })
  const selected = context.locator('.context-message-selected')
  await expect(selected).toBeInViewport()
  await expect(selected).toContainText(note)
  await expect(selected).toBeFocused()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)

  await page.keyboard.press('Escape')
  await expect(context).toHaveCount(0)
  await expect(result).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(search).toHaveCount(0)
  await expect(conversation.getByRole('region', { name: 'История сообщений', exact: true })).toBeVisible()
})
