import { randomBytes } from 'node:crypto'
import { expect, test, type Page, type Response } from '@playwright/test'
import { narrowViewport, registerUser, sendMessage, signIn } from './support/chat'
import { createConversationStreamProxy } from './support/conversation-stream-proxy'

function isConversationStream(response: Response) {
  return response.ok() && /^\/api\/conversations\/\d+\/events$/.test(new URL(response.url()).pathname)
}

function isCatchUp(response: Response) {
  const url = new URL(response.url())
  return (
    response.ok() && /^\/api\/conversations\/\d+\/messages$/.test(url.pathname) &&
    url.searchParams.has('after_id')
  )
}

test('delivers direct messages live and reads missed messages after reconnecting', async ({ page: alice, browser, baseURL }) => {
  if (!baseURL) {
    throw new Error('The browser scenario requires a base URL')
  }
  const suffix = randomBytes(8).toString('hex')
  const aliceUsername = `alice_${suffix}`
  const borisUsername = `boris_${suffix}`
  const message = 'Привет, Борис!'
  const missedMessage = 'Это сообщение отправлено во время разрыва'
  const proxy = await createConversationStreamProxy(baseURL)
  const borisContext = await browser.newContext({ baseURL: proxy.url, viewport: narrowViewport })
    .catch(async (error) => {
      await proxy.close()
      throw error
    })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, aliceUsername, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')
    await alice.getByRole('button', { name: 'Выйти', exact: true }).click()
    await signIn(alice, aliceUsername)

    await alice.getByText('Новый диалог', { exact: true }).click()
    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог' }).click()
    await alice.getByRole('button', { name: 'Борис', exact: true }).click()

    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    await expect(alice.getByRole('region', { name: 'Переписки', exact: true })).toBeVisible()
    await expect(aliceHistory).toBeVisible()
    const borisList = boris.getByRole('region', { name: 'Переписки', exact: true })
    const borisListHeading = borisList.getByRole('heading', { name: 'Переписки', exact: true })
    const aliceConversation = borisList.getByRole('button', { name: 'Алиса', exact: true })
    await expect(aliceConversation).toBeVisible()
    await expect(borisList.locator('.conversation-list')).toHaveCSS('max-height', 'none')
    await borisListHeading.focus()
    await boris.keyboard.press('Tab')
    await expect(aliceConversation).toBeFocused()
    const initialStream = boris.waitForResponse(isConversationStream)
    const initialRead = boris.waitForResponse(isCatchUp)
    await boris.keyboard.press('Enter')
    await initialStream
    await (await initialRead).finished()

    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    await expect(borisHistory.getByRole('region', { name: 'История сообщений' })).toHaveCSS('overflow-y', 'auto')
    await expect(borisHistory.getByText('В этой переписке пока нет сообщений.')).toBeVisible()
    const liveRead = boris.waitForResponse(isCatchUp)
    await sendMessage(aliceHistory, message)
    const sentMessage = aliceHistory.getByRole('listitem').filter({ hasText: message })
    const receivedMessage = borisHistory.getByRole('listitem').filter({ hasText: message })
    await expect(sentMessage.getByText(aliceUsername, { exact: true })).toBeVisible()
    await expect(receivedMessage.getByText(aliceUsername, { exact: true })).toBeVisible()
    const liveHistory = await (await liveRead).json()
    const lastReadId: number = liveHistory.messages[0].id

    const beforeDisconnect = await boris.evaluate(() => performance.timeOrigin)
    proxy.pause()
    await sendMessage(aliceHistory, missedMessage)
    await expect(borisHistory.getByText(missedMessage, { exact: true })).toHaveCount(0)

    const reconnected = boris.waitForResponse(isConversationStream)
    const recoveredHistory = boris.waitForResponse(isCatchUp)
    proxy.resume()
    await reconnected
    expect(new URL((await recoveredHistory).url()).searchParams.get('after_id')).toBe(String(lastReadId))
    await expect(borisHistory.getByText(missedMessage, { exact: true })).toBeVisible()
    const recoveredMessage = borisHistory.getByRole('listitem').filter({ hasText: missedMessage })
    await expect(recoveredMessage.getByText(aliceUsername, { exact: true })).toHaveCount(0)
    await expect(borisHistory.getByText(message, { exact: true })).toHaveCount(1)
    expect(await boris.evaluate(() => performance.timeOrigin)).toBe(beforeDisconnect)

    await expect(borisList).toBeHidden()
    const back = borisHistory.getByRole('button', { name: 'К списку переписок', exact: true })
    await expect(back).toBeFocused()
    await boris.keyboard.press('Enter')

    await expect(borisHistory).toBeHidden()
    await expect(borisListHeading).toBeFocused()
    await boris.keyboard.press('Tab')
    await expect(aliceConversation).toBeFocused()
    await expect
      .poll(() => boris.evaluate(() => document.documentElement.scrollWidth))
      .toBeLessThanOrEqual(narrowViewport.width)
  } finally {
    await borisContext.close().finally(() => proxy.close())
  }
})

async function stubLongHistory(page: Page, firstUnreadId?: number) {
  const createdAt = '2026-12-17T10:00:00Z'
  const readMarkers: number[] = []
  const messages = Array.from({ length: 40 }, (_, index) => ({
    id: 40 - index,
    conversation_id: 1,
    sender_user_id: 2,
    sender_username: 'boris',
    kind: 'sent',
    text: `Сообщение ${40 - index}`,
    created_at: createdAt,
  }))
  await page.setViewportSize(narrowViewport)
  await page.route('**/api/users/me', (route) => route.fulfill({
    json: { id: 1, username: 'alice', name: 'Алиса', created_at: createdAt },
  }))
  await page.route('**/api/conversations', (route) => route.fulfill({
    json: [{
      id: 1,
      type: 'direct',
      title: 'Борис',
      created_at: createdAt,
      has_unread: firstUnreadId !== undefined,
      first_unread_message_id: firstUnreadId,
      last_message: messages[0],
    }],
  }))
  await page.route('**/api/conversations/invitations', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/conversations/1/messages/read-marker', (route) => {
    const request = route.request()
    expect(request.method()).toBe('PUT')
    readMarkers.push(request.postDataJSON().message_id)
    return route.fulfill({ status: 204 })
  })
  await page.route(/\/api\/conversations(?:\/1)?\/events$/, (route) => route.fulfill({
    contentType: 'text/event-stream',
    body: ': connected\n\n',
  }))
  await page.route((url) => url.pathname === '/api/conversations/1/messages', (route) => {
    const query = new URL(route.request().url()).searchParams
    return route.fulfill({
      json: query.has('after_id')
        ? { messages: [], next_cursor: null }
        : query.has('before_id')
          ? { messages: messages.slice(30), next_cursor: null }
          : { messages: messages.slice(0, 30), next_cursor: 11 },
    })
  })
  return readMarkers
}

test('scrolls long history inside the conversation and keeps the view when loading older messages', async ({ page }) => {
  await stubLongHistory(page)
  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()
  const conversation = page.getByRole('region', { name: 'Борис', exact: true })
  const history = conversation.getByRole('region', { name: 'История сообщений' })
  await expect(history.getByText('Сообщение 40', { exact: true })).toBeInViewport()
  await expect(conversation.getByRole('textbox', { name: 'Сообщение' })).toBeInViewport()
  const panelHeight = await conversation.evaluate((panel) => panel.getBoundingClientRect().height)

  const jump = conversation.getByRole('button', { name: 'К последним сообщениям' })
  await expect(jump).toHaveCount(0)
  await history.evaluate((element) => { element.scrollTop = 0 })
  await expect(jump).toBeInViewport()
  await jump.press('Enter')
  await expect(history.getByText('Сообщение 40', { exact: true })).toBeInViewport()
  await expect(jump).toHaveCount(0)
  await expect(history).toBeFocused()

  await history.evaluate((element) => { element.scrollTop = 0 })
  const first = history.getByText('Сообщение 11', { exact: true })
  const offset = () => first.evaluate((element) =>
    element.getBoundingClientRect().top - element.closest('.history-body')!.getBoundingClientRect().top,
  )
  const before = await offset()
  await history.getByRole('button', { name: 'Загрузить более ранние сообщения' }).click()

  await expect(history.getByText('Сообщение 1', { exact: true })).toBeAttached()
  await expect.poll(async () => Math.abs(await offset() - before)).toBeLessThan(2)
  expect(await conversation.evaluate((panel) => panel.getBoundingClientRect().height)).toBe(panelHeight)
})

test('advances the read marker only as unread messages enter the viewport', async ({ page }) => {
  const firstUnreadId = 15
  const readMarkers = await stubLongHistory(page, firstUnreadId)
  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const history = page.getByRole('region', { name: 'История сообщений' })
  const latest = history.getByText('Сообщение 40', { exact: true })
  await expect(history.getByText(`Сообщение ${firstUnreadId}`, { exact: true })).toBeInViewport()
  await expect(latest).toBeAttached()
  await expect(latest).not.toBeInViewport()
  await expect.poll(() => readMarkers.at(-1) ?? 0).toBeGreaterThanOrEqual(firstUnreadId)
  const initialMarker = readMarkers.at(-1) ?? 0
  expect(initialMarker).toBeLessThan(40)

  await history.evaluate((element) => { element.scrollTop += element.clientHeight })
  await expect.poll(() => readMarkers.at(-1) ?? 0).toBeGreaterThan(initialMarker)
  await expect(latest).not.toBeInViewport()
  expect(readMarkers.at(-1)).toBeLessThan(40)

  await history.evaluate((element) => { element.scrollTop = element.scrollHeight })
  await expect(latest).toBeInViewport()
  await expect.poll(() => readMarkers.at(-1)).toBe(40)
})
