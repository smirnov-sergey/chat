import { randomBytes, randomUUID } from 'node:crypto'
import { expect, test, type Page, type Response, type Route } from '@playwright/test'
import type { ConversationMessage } from '../src/api/conversations'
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
  const greeting = 'Привет, Борис!'
  const secondLine = 'Пишу с новой строки.'
  const message = `${greeting}\n${secondLine}`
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
    const composer = aliceHistory.getByRole('textbox', { name: 'Сообщение' })
    await composer.fill(greeting)
    const composerHeight = () => composer.evaluate((field) => field.getBoundingClientRect().height)
    const singleLineHeight = await composerHeight()
    await composer.press('End')
    await composer.press('Shift+Enter')
    await expect(composer).toHaveValue(`${greeting}\n`)
    await composer.pressSequentially(secondLine)
    await expect(composer).toHaveValue(message)
    await expect.poll(composerHeight).toBeGreaterThan(singleLineHeight)
    await composer.press('Enter')
    await expect(composer).toHaveValue('')
    await expect.poll(composerHeight).toBe(singleLineHeight)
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

test('updates direct read receipts live and after reconnecting the sender list stream', async ({ page: boris, browser, baseURL }) => {
  if (!baseURL) {
    throw new Error('The browser scenario requires a base URL')
  }
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const proxy = await createConversationStreamProxy(baseURL, 'list')
  const aliceContext = await browser.newContext({ baseURL: proxy.url, viewport: { width: 1280, height: 800 } })
    .catch(async (error) => {
      await proxy.close()
      throw error
    })

  try {
    const alice = await aliceContext.newPage()
    await boris.setViewportSize(narrowViewport)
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
    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    const first = 'Первое подтверждение прочтения'
    const second = 'Подтверждение после переподключения'
    const outgoingReceipt = (text: string) => aliceHistory.locator('.message-outgoing')
      .filter({ hasText: text }).locator('.message-read-receipt')
    const previewReceipt = aliceRow.locator('.message-read-receipt')

    await sendMessage(aliceHistory, first)
    await expect(outgoingReceipt(first)).toHaveText('✓')
    await expect(previewReceipt).toHaveAttribute('aria-label', 'Отправлено')
    await expect(borisRow.getByText(first, { exact: true })).toBeVisible()
    await expect(borisRow.locator('.message-read-receipt')).toHaveCount(0)
    await expect(borisRow.locator('.conversation-unread')).toBeVisible()

    await borisRow.click()
    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    await expect(borisHistory.getByText(first, { exact: true })).toBeInViewport()
    await expect(borisHistory.locator('.message-read-receipt')).toHaveCount(0)
    await expect(outgoingReceipt(first)).toHaveText('✓✓')
    await expect(previewReceipt).toHaveAttribute('aria-label', 'Прочитано')
    await borisHistory.getByRole('button', { name: 'К списку переписок' }).click()
    await expect(borisRow.locator('.conversation-unread')).toHaveCount(0)

    await sendMessage(aliceHistory, second)
    await expect(outgoingReceipt(first)).toHaveText('✓✓')
    await expect(outgoingReceipt(second)).toHaveText('✓')
    await expect(aliceRow.getByText(second, { exact: true })).toBeVisible()
    await expect(previewReceipt).toHaveText('✓')
    await expect(borisRow.getByText(second, { exact: true })).toBeVisible()
    await expect(borisRow.locator('.conversation-unread')).toBeVisible()
    const messageId = Number(await aliceHistory.locator('.message-outgoing').filter({ hasText: second }).getAttribute('data-message-id'))
    const composer = aliceHistory.getByRole('textbox', { name: 'Сообщение' })
    await composer.fill('Черновик во время переподключения')
    const timeOrigin = await alice.evaluate(() => performance.timeOrigin)

    const isList = (response: Response) => response.ok() && response.request().method() === 'GET' &&
      new URL(response.url()).pathname === '/api/conversations'
    const disconnectedRefresh = alice.waitForResponse(isList)
    proxy.pause()
    await (await disconnectedRefresh).finished()
    const read = boris.waitForResponse((response) => response.status() === 204 &&
      response.request().method() === 'PUT' && new URL(response.url()).pathname.endsWith('/messages/read-marker') &&
      response.request().postDataJSON().message_id === messageId)
    await borisRow.click()
    await expect(borisHistory.getByText(second, { exact: true })).toBeInViewport()
    await read
    await expect(outgoingReceipt(second)).toHaveText('✓')

    const reconnected = alice.waitForResponse((response) => response.ok() &&
      new URL(response.url()).pathname === '/api/conversations/events')
    const refreshed = alice.waitForResponse(isList)
    proxy.resume()
    await reconnected
    await (await refreshed).finished()
    await expect(outgoingReceipt(second)).toHaveText('✓✓')
    await expect(previewReceipt).toHaveAttribute('aria-label', 'Прочитано')
    await expect(composer).toHaveValue('Черновик во время переподключения')
    await expect(aliceHistory.locator('.message-outgoing')).toHaveCount(2)
    expect(await alice.evaluate(() => performance.timeOrigin)).toBe(timeOrigin)
  } finally {
    await aliceContext.close().finally(() => proxy.close())
  }
})

test('recovers and retries a message whose saved HTTP response was lost', async ({ page: alice, browser, baseURL }) => {
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const text = 'Сообщение с потерянным ответом сервера'
  const borisContext = await browser.newContext({ baseURL })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, `alice_${suffix}`, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')

    // Keep history catch-up explicit while all message requests use the real API.
    await alice.route(/\/api\/conversations\/\d+\/events$/, (route) => route.fulfill({ status: 204 }))
    const attempts: { clientMessageId: string; message: ConversationMessage }[] = []
    let dropNextResponse = true
    await alice.route((url) => /^\/api\/conversations\/\d+\/messages$/.test(url.pathname), async (route) => {
      if (route.request().method() !== 'POST') return route.fallback()

      const { client_message_id } = route.request().postDataJSON()
      const response = await route.fetch()
      expect(response.status()).toBe(201)
      const message: ConversationMessage = await response.json()
      expect(message.client_message_id).toBe(client_message_id)
      attempts.push({ clientMessageId: client_message_id, message })

      if (dropNextResponse) {
        dropNextResponse = false
        return route.abort('failed')
      }
      return route.fulfill({ response })
    })

    await alice.getByText('Новый диалог', { exact: true }).click()
    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог', exact: true }).click()
    await alice.getByRole('button', { name: 'Борис', exact: true }).click()

    const conversation = alice.getByRole('region', { name: 'Борис', exact: true })
    const history = conversation.getByRole('region', { name: 'История сообщений', exact: true })
    const composer = conversation.getByRole('textbox', { name: 'Сообщение', exact: true })
    const send = conversation.getByRole('button', { name: 'Отправить', exact: true })
    const refresh = conversation.getByRole('button', { name: 'Обновить историю', exact: true })
    const sendError = conversation.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
    const messages = history.getByText(text, { exact: true })

    await composer.fill(text)
    await send.click()
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(text)
    expect(attempts).toHaveLength(1)
    const first = attempts[0]
    const messagesPath = `/api/conversations/${first.message.conversation_id}/messages`

    await refresh.click()
    await expect(messages).toHaveCount(1)
    await expect(history.locator('.message-outgoing .message-read-receipt')).toHaveText(['✓'])
    await expect(composer).toHaveValue('')
    await expect(sendError).toHaveCount(0)
    expect(attempts).toHaveLength(1)

    // Sending the same text deliberately is a new attempt; losing its response must not duplicate it on retry.
    dropNextResponse = true
    await composer.fill(text)
    await send.click()
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(text)
    expect(attempts).toHaveLength(2)
    const second = attempts[1]
    expect(second.clientMessageId).not.toBe(first.clientMessageId)
    expect(second.message.id).not.toBe(first.message.id)

    await send.click()
    await expect(composer).toHaveValue('')
    await expect(sendError).toHaveCount(0)
    await expect(messages).toHaveCount(2)
    await expect(history.locator('.message-outgoing .message-read-receipt')).toHaveText(['✓', '✓'])
    expect(attempts).toHaveLength(3)
    expect(attempts[2].clientMessageId).toBe(second.clientMessageId)
    expect(attempts[2].message.id).toBe(second.message.id)
    expect(attempts[2].message.created_at).toBe(second.message.created_at)

    const response = await boris.request.get(messagesPath)
    expect(response.ok()).toBe(true)
    const page = await response.json()
    expect(page.next_cursor).toBeNull()
    expect(page.messages).toEqual([
      expect.objectContaining({ id: second.message.id, client_message_id: second.clientMessageId, text }),
      expect.objectContaining({ id: first.message.id, client_message_id: first.clientMessageId, text }),
    ])
  } finally {
    await borisContext.close()
  }
})

async function prepareUnreadDialog(alice: Page, boris: Page) {
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const longMessage = Array.from({ length: 28 }, (_, index) => `Строка ${index + 1}`).join('\n')
  const lastMessage = 'Последнее непрочитанное сообщение'
  await registerUser(alice, `alice_${suffix}`, 'Алиса')
  await registerUser(boris, borisUsername, 'Борис')

  await alice.getByText('Новый диалог', { exact: true }).click()
  await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
  await alice.getByRole('button', { name: 'Начать диалог', exact: true }).click()
  await alice.getByRole('button', { name: 'Борис', exact: true }).click()
  const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
  async function send(text: string): Promise<{ id: number; conversation_id: number }> {
    const sent = alice.waitForResponse((response) =>
      response.status() === 201 && response.request().method() === 'POST' &&
      /\/api\/conversations\/\d+\/messages$/.test(new URL(response.url()).pathname),
    )
    await sendMessage(aliceHistory, text)
    return (await sent).json()
  }
  const { id: firstId, conversation_id: conversationId } = await send(longMessage)
  const { id: lastId } = await send(lastMessage)
  const row = boris.getByRole('region', { name: 'Переписки', exact: true })
    .getByRole('button', { name: 'Алиса', exact: true })
  const badge = row.getByText('Непрочитано', { exact: true })
  await expect(row.getByText(lastMessage, { exact: true })).toBeVisible()
  await expect(badge).toBeVisible()

  const list = await boris.request.get('/api/conversations')
  expect(list.ok()).toBe(true)
  expect(await list.json(), 'The running backend must return first_unread_message_id').toContainEqual(
    expect.objectContaining({ id: conversationId, first_unread_message_id: firstId }),
  )

  const isReadMarker = (response: Response) =>
    response.status() === 204 && response.request().method() === 'PUT' &&
    new URL(response.url()).pathname === `/api/conversations/${conversationId}/messages/read-marker`
  return { row, badge, firstId, lastId, lastMessage, conversationId, isReadMarker }
}

test('clears the unread badge after the last message enters view', async ({ page: alice, browser, baseURL }) => {
  const borisContext = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } })

  try {
    const boris = await borisContext.newPage()
    const { row, badge, firstId, lastId, lastMessage, isReadMarker } = await prepareUnreadDialog(alice, boris)

    const firstRead = boris.waitForResponse(isReadMarker)
    await row.click()
    const history = boris.getByRole('region', { name: 'История сообщений', exact: true })
    const last = history.getByText(lastMessage, { exact: true })
    await expect(last).toBeAttached()
    await expect(last).not.toBeInViewport()
    expect((await firstRead).request().postDataJSON().message_id).toBe(firstId)
    await expect(badge).toBeVisible()

    const finalRead = boris.waitForResponse((response) =>
      isReadMarker(response) && response.request().postDataJSON().message_id === lastId,
    )
    await history.evaluate((element) => { element.scrollTop = element.scrollHeight })
    await expect(last).toBeInViewport()
    await finalRead
    await expect(badge).toHaveCount(0)
  } finally {
    await borisContext.close()
  }
})

test('reopens the conversation at the first unread message after a partial read', async ({ page }) => {
  const firstUnreadId = 15
  const { readMarkers } = await stubLongHistory(page, firstUnreadId)
  await page.route('**/api/conversations/events', (route) => route.fulfill({
    contentType: 'text/event-stream',
    body: 'retry: 100\nevent: conversations_changed\ndata: {}\n\n',
  }))

  await page.goto('/')
  const row = page.getByRole('button', { name: 'Борис', exact: true })
  await row.click()
  const history = page.getByRole('region', { name: 'История сообщений', exact: true })
  await expect(history.getByText('Сообщение 40', { exact: true })).not.toBeInViewport()
  await expect.poll(() => readMarkers.at(-1) ?? 0).toBeGreaterThanOrEqual(firstUnreadId)

  await page.getByRole('button', { name: 'К списку переписок', exact: true }).click()
  await expect(history).toBeHidden()
  const firstRemaining = (readMarkers.at(-1) ?? 0) + 1
  expect(firstRemaining).toBeGreaterThan(firstUnreadId)
  expect(firstRemaining).toBeLessThanOrEqual(40)
  await page.waitForResponse(async (response) => {
    if (!response.ok() || new URL(response.url()).pathname !== '/api/conversations') {
      return false
    }
    const [conversation] = await response.json()
    return conversation.first_unread_message_id === firstRemaining
  })
  await expect(row).toHaveAccessibleDescription('Непрочитано')
  await row.click()

  const divider = history.getByText('Непрочитанные сообщения', { exact: true })
  await expect(divider).toBeInViewport()
  await expect(history.getByText(`Сообщение ${firstRemaining}`, { exact: true })).toBeInViewport()
  await expect.poll(() => divider.evaluate((element) => element.nextElementSibling?.getAttribute('data-message-id')))
    .toBe(String(firstRemaining))
})

async function stubLongHistory(page: Page, firstUnreadId?: number) {
  const createdAt = '2026-12-17T10:00:00Z'
  const readMarkers: number[] = []
  const messages: ConversationMessage[] = Array.from({ length: 40 }, (_, index) => ({
    id: 40 - index,
    conversation_id: 1,
    sender_user_id: 2,
    sender_username: 'boris',
    kind: 'sent' as const,
    client_message_id: randomUUID(),
    text: `Сообщение ${40 - index}`,
    created_at: createdAt,
  }))
  await page.setViewportSize(narrowViewport)
  await page.route('**/api/users/me', (route) => route.fulfill({
    json: { id: 1, username: 'alice', name: 'Алиса', created_at: createdAt },
  }))
  await page.route('**/api/conversations', (route) => {
    const nextUnreadId = firstUnreadId === undefined
      ? undefined
      : Math.max(firstUnreadId, (readMarkers.at(-1) ?? 0) + 1)
    const hasUnread = nextUnreadId !== undefined && nextUnreadId <= messages[0].id
    return route.fulfill({
      json: [{
        id: 1,
        type: 'direct',
        title: 'Борис',
        created_at: createdAt,
        has_unread: hasUnread,
        first_unread_message_id: hasUnread ? nextUnreadId : undefined,
        last_message: messages[0],
      }],
    })
  })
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
    const afterId = query.get('after_id')
    return route.fulfill({
      json: afterId !== null
        ? { messages: messages.filter((message) => message.id > Number(afterId)).reverse(), next_cursor: null }
        : query.has('before_id')
          ? { messages: messages.slice(30), next_cursor: null }
          : { messages: messages.slice(0, 30), next_cursor: 11 },
    })
  })
  function appendMessage(text: string, sender: { sender_user_id: number; sender_username: string }, clientMessageId: string = randomUUID()) {
    const message = { ...messages[0], ...sender, id: messages[0].id + 1, text, client_message_id: clientMessageId }
    messages.unshift(message)
    return message
  }

  return {
    readMarkers,
    appendMessage,
    appendIncomingMessage: (text: string) => appendMessage(text, { sender_user_id: 2, sender_username: 'boris' }),
  }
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
  const { readMarkers } = await stubLongHistory(page, firstUnreadId)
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

async function openHistoryWithIncomingUpdates(page: Page) {
  const { readMarkers, appendIncomingMessage } = await stubLongHistory(page)
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({
    contentType: 'text/event-stream',
    body: 'retry: 100\nevent: messages_changed\ndata: {}\n\n',
  }))

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()
  const history = page.getByRole('region', { name: 'История сообщений' })
  await expect.poll(() => readMarkers.at(-1)).toBe(40)
  return { history, readMarkers, appendIncomingMessage }
}

async function receiveMessageWhileViewingOlderHistory(page: Page) {
  const { history, readMarkers, appendIncomingMessage } = await openHistoryWithIncomingUpdates(page)
  await history.evaluate((element) => { element.scrollTop = 0 })
  const jump = page.getByRole('button', { name: /^К последним сообщениям/ })
  await expect(jump).toBeInViewport()
  const previousScrollTop = await history.evaluate((element) => element.scrollTop)

  const incoming = appendIncomingMessage('Новое сообщение во время чтения истории')
  const message = history.getByText(incoming.text, { exact: true })
  await expect(message).toBeAttached()
  await expect(message).not.toBeInViewport()
  await expect(jump).toHaveAccessibleName('К последним сообщениям. Новых сообщений — 1')
  return { history, jump, message, incoming, readMarkers, previousScrollTop }
}

test('keeps new incoming messages unread while older history is visible', async ({ page }) => {
  const { history, message, incoming, readMarkers, previousScrollTop } = await receiveMessageWhileViewingOlderHistory(page)
  expect(await history.evaluate((element) => element.scrollTop)).toBe(previousScrollTop)
  expect(readMarkers.at(-1)).toBe(40)

  await history.evaluate((element) => { element.scrollTop = element.scrollHeight })
  await expect(message).toBeInViewport()
  await expect.poll(() => readMarkers.at(-1)).toBe(incoming.id)
})

test('jumping to the latest messages clears the new-message count and divider', async ({ page }) => {
  const { history, jump, message, incoming, readMarkers } = await receiveMessageWhileViewingOlderHistory(page)
  const divider = history.getByText('Новые сообщения', { exact: true })
  await expect(divider).toBeAttached()

  await jump.click()

  await expect(message).toBeInViewport()
  await expect(jump).toHaveCount(0)
  await expect(divider).toHaveCount(0)
  await expect.poll(() => readMarkers.at(-1)).toBe(incoming.id)

  await history.evaluate((element) => { element.scrollTop = 0 })
  await expect(jump).toHaveAccessibleName('К последним сообщениям')
  await expect(divider).toHaveCount(0)
})

test('follows and marks an incoming message as read when already at the bottom', async ({ page }) => {
  const { history, readMarkers, appendIncomingMessage } = await openHistoryWithIncomingUpdates(page)
  const distanceFromBottom = () => history.evaluate((element) =>
    Math.abs(element.scrollHeight - element.clientHeight - element.scrollTop),
  )
  await expect.poll(distanceFromBottom).toBeLessThan(2)

  const incoming = appendIncomingMessage('Новое сообщение в конце открытой истории')

  await expect(history.getByText(incoming.text, { exact: true })).toBeInViewport({ ratio: 1 })
  await expect.poll(distanceFromBottom).toBeLessThan(2)
  await expect.poll(() => readMarkers.at(-1)).toBe(incoming.id)
  await expect(page.getByRole('button', { name: /^К последним сообщениям/ })).toHaveCount(0)
  await expect(history.getByText('Новые сообщения', { exact: true })).toHaveCount(0)
})

test('caps the height of a long draft and scrolls inside the composer', async ({ page }) => {
  await stubLongHistory(page)
  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const history = page.getByRole('region', { name: 'История сообщений' })
  const draftWithLines = (count: number) =>
    Array.from({ length: count }, (_, index) => `Строка ${index + 1}`).join('\n')
  const height = () => composer.evaluate((field) => field.getBoundingClientRect().height)

  await composer.fill(draftWithLines(24))
  // At the 800px viewport height the 10rem cap is 160px.
  await expect.poll(height).toBe(160)
  await composer.fill(draftWithLines(48))
  await expect.poll(height).toBe(160)

  const historyScrollTop = await history.evaluate((element) => element.scrollTop)
  const fieldScroll = await composer.evaluate((field) => {
    field.scrollTop = 0
    field.scrollTop = field.scrollHeight
    return { top: field.scrollTop, max: field.scrollHeight - field.clientHeight }
  })

  expect(fieldScroll.max).toBeGreaterThan(0)
  expect(fieldScroll.top).toBe(fieldScroll.max)
  expect(await history.evaluate((element) => element.scrollTop)).toBe(historyScrollTop)
})

test('restores the composer to one line after sending a long message', async ({ page }) => {
  await stubLongHistory(page)
  let confirmSend!: () => void
  const confirmation = new Promise<void>((resolve) => { confirmSend = resolve })
  await page.route('**/api/conversations/1/messages', async (route) => {
    const request = route.request()
    if (request.method() !== 'POST') return route.fallback()

    await confirmation
    return route.fulfill({
      status: 201,
      json: {
        id: 41,
        conversation_id: 1,
        sender_user_id: 1,
        sender_username: 'alice',
        kind: 'sent',
        client_message_id: request.postDataJSON().client_message_id,
        text: request.postDataJSON().text,
        created_at: '2026-12-17T10:01:00Z',
      },
    })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const height = () => composer.evaluate((field) => field.getBoundingClientRect().height)
  await expect(composer).toBeVisible()
  const singleLineHeight = await height()
  const draft = Array.from({ length: 24 }, (_, index) => `Строка ${index + 1}`).join('\n')

  await composer.fill(draft)
  await expect.poll(height).toBeGreaterThan(singleLineHeight)
  try {
    await page.getByRole('button', { name: 'Отправить', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Отправляем…', exact: true })).toBeDisabled()
    await expect(composer).toHaveValue(draft)
  } finally {
    confirmSend()
  }

  await expect(composer).toHaveValue('')
  await expect.poll(height).toBe(singleLineHeight)
  const history = page.getByRole('region', { name: 'История сообщений' })
  await expect(history.getByText(draft, { exact: true })).toBeVisible()
})

test('preserves the long draft and composer height when sending fails', async ({ page }) => {
  await stubLongHistory(page)
  await page.route('**/api/conversations/1/messages', (route) => {
    if (route.request().method() !== 'POST') return route.fallback()

    return route.fulfill({ status: 500 })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const height = () => composer.evaluate((field) => field.getBoundingClientRect().height)
  await expect(composer).toBeVisible()
  const singleLineHeight = await height()
  const draft = Array.from({ length: 24 }, (_, index) => `Строка ${index + 1}`).join('\n')

  await composer.fill(draft)
  await expect.poll(height).toBeGreaterThan(singleLineHeight)
  const draftHeight = await height()
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()

  await expect(page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })).toBeVisible()
  await expect(composer).toHaveValue(draft)
  expect(await height()).toBe(draftHeight)
})

test('clears and shrinks the composer after refreshing history and retrying a failed send', async ({ page }) => {
  const { appendIncomingMessage } = await stubLongHistory(page)
  let sendAttempts = 0
  await page.route('**/api/conversations/1/messages', (route) => {
    const request = route.request()
    if (request.method() !== 'POST') return route.fallback()

    sendAttempts += 1
    if (sendAttempts === 1) return route.fulfill({ status: 500 })

    return route.fulfill({
      status: 201,
      json: {
        id: 42,
        conversation_id: 1,
        sender_user_id: 1,
        sender_username: 'alice',
        kind: 'sent',
        client_message_id: request.postDataJSON().client_message_id,
        text: request.postDataJSON().text,
        created_at: '2026-12-17T10:01:00Z',
      },
    })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const history = page.getByRole('region', { name: 'История сообщений' })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const send = page.getByRole('button', { name: 'Отправить', exact: true })
  const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
  const height = () => composer.evaluate((field) => field.getBoundingClientRect().height)
  await expect(composer).toBeVisible()
  const singleLineHeight = await height()
  const draft = Array.from({ length: 24 }, (_, index) => `Строка ${index + 1}`).join('\n')

  await composer.fill(draft)
  await expect.poll(height).toBeGreaterThan(singleLineHeight)
  await send.click()
  await expect(sendError).toBeVisible()

  const missed = appendIncomingMessage('Сообщение из обновлённой истории')
  await Promise.all([
    page.waitForResponse(isCatchUp),
    page.getByRole('button', { name: 'Обновить историю', exact: true }).click(),
  ])
  await expect(history.getByText(missed.text, { exact: true })).toBeVisible()
  await expect(composer).toHaveValue(draft)

  await send.click()
  await expect(history.getByText(draft, { exact: true })).toBeVisible()
  await expect(composer).toHaveValue('')
  await expect.poll(height).toBe(singleLineHeight)
  await expect(sendError).toHaveCount(0)
  expect(sendAttempts).toBe(2)
})

test('preserves the draft and allows retrying a failed history refresh after a send error', async ({ page }) => {
  const { appendIncomingMessage } = await stubLongHistory(page)
  // Stop SSE reconnects so only the refresh button starts catch-up requests.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))

  let failRefresh = true
  await page.route((url) => url.pathname === '/api/conversations/1/messages', (route) => {
    const request = route.request()
    const isRefresh = request.method() === 'GET' && new URL(request.url()).searchParams.has('after_id')
    if (request.method() === 'POST' || (isRefresh && failRefresh)) {
      return route.fulfill({ status: 500 })
    }
    return route.fallback()
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const history = page.getByRole('region', { name: 'История сообщений' })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const refresh = page.getByRole('button', { name: 'Обновить историю', exact: true })
  const refreshError = history.getByRole('alert').filter({ hasText: 'Не удалось загрузить новые сообщения.' })
  const draft = Array.from({ length: 24 }, (_, index) => `Строка ${index + 1}`).join('\n')

  await composer.fill(draft)
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })).toBeVisible()

  const missed = appendIncomingMessage('Сообщение после повтора обновления')
  const missedMessage = history.getByText(missed.text, { exact: true })
  await refresh.click()
  await expect(refreshError).toBeVisible()
  await expect(missedMessage).toHaveCount(0)
  await expect(composer).toHaveValue(draft)
  await expect(refresh).toBeEnabled()

  failRefresh = false
  await refresh.click()
  await expect(missedMessage).toBeVisible()
  await expect(refreshError).toHaveCount(0)
  await expect(composer).toHaveValue(draft)
})

test('recovers a saved outgoing message without duplicating it on another refresh', async ({ page }) => {
  const { appendMessage } = await stubLongHistory(page)
  // Stop SSE reconnects so the saved message arrives through the manual refresh.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))

  let sendAttempts = 0
  let saved: ReturnType<typeof appendMessage> | undefined
  await page.route('**/api/conversations/1/messages', (route) => {
    const request = route.request()
    if (request.method() !== 'POST') return route.fallback()

    sendAttempts += 1
    const body = request.postDataJSON()
    saved = appendMessage(body.text, { sender_user_id: 1, sender_username: 'alice' }, body.client_message_id)
    return route.fulfill({ status: 500 })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const text = 'Сообщение сохранилось до ошибки отправки'
  const history = page.getByRole('region', { name: 'История сообщений' })
  const savedMessage = history.getByText(text, { exact: true })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const send = page.getByRole('button', { name: 'Отправить', exact: true })
  await composer.fill(text)
  await send.click()
  await expect(page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })).toBeVisible()
  await expect(savedMessage).toHaveCount(0)

  const refresh = page.getByRole('button', { name: 'Обновить историю', exact: true })
  await refresh.click()
  await expect(savedMessage).toBeVisible()
  await expect(composer).toHaveValue('')
  await expect(send).toBeDisabled()

  const newerText = 'Сообщение из второго обновления'
  await page.route((url) => url.pathname === '/api/conversations/1/messages' && url.searchParams.has('after_id'), (route) => {
    if (!saved) throw new Error('Expected the first send to save a message')

    const newerMessage = { ...saved, id: saved.id + 1, text: newerText, client_message_id: randomUUID() }
    return route.fulfill({ json: { messages: [saved, newerMessage], next_cursor: null } })
  })

  await refresh.click()
  await expect(history.getByText(newerText, { exact: true })).toBeVisible()
  await expect(savedMessage).toHaveCount(1)
  expect(sendAttempts).toBe(1)
})

test('preserves the edited draft when refreshing history recovers a sent message', async ({ page }) => {
  const { appendMessage } = await stubLongHistory(page)
  // Stop SSE reconnects so recovery happens through the manual refresh.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))
  await page.route('**/api/conversations/1/messages', (route) => {
    const request = route.request()
    if (request.method() !== 'POST') return route.fallback()

    const body = request.postDataJSON()
    appendMessage(body.text, { sender_user_id: 1, sender_username: 'alice' }, body.client_message_id)
    return route.fulfill({ status: 500 })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const originalDraft = 'Исходное сообщение'
  const editedDraft = 'Новый черновик после ошибки'
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const history = page.getByRole('region', { name: 'История сообщений' })
  const savedMessage = history.getByText(originalDraft, { exact: true })
  const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })

  await composer.fill(originalDraft)
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(sendError).toBeVisible()
  await expect(savedMessage).toHaveCount(0)

  await composer.fill(editedDraft)
  await page.getByRole('button', { name: 'Обновить историю', exact: true }).click()

  await expect(savedMessage).toBeVisible()
  await expect(sendError).toHaveCount(0)
  await expect(composer).toHaveValue(editedDraft)
})

const draftAfterSendError = 'Черновик после ошибки отправки'

for (const { scenario, text, sender, sameClientID } of [
  {
    scenario: 'an incoming message with the same text',
    text: draftAfterSendError,
    sender: { sender_user_id: 2, sender_username: 'boris' },
    sameClientID: true,
  },
  {
    scenario: 'a new outgoing message with different text',
    text: 'Другое исходящее сообщение',
    sender: { sender_user_id: 1, sender_username: 'alice' },
    sameClientID: false,
  },
  {
    scenario: 'a new outgoing message with the same text but a different client ID',
    text: draftAfterSendError,
    sender: { sender_user_id: 1, sender_username: 'alice' },
    sameClientID: false,
  },
  {
    scenario: 'an outgoing message with the same client ID but different text',
    text: 'Другой текст с тем же идентификатором',
    sender: { sender_user_id: 1, sender_username: 'alice' },
    sameClientID: true,
  },
]) {
  test(`preserves the draft when a history refresh finds ${scenario}`, async ({ page }) => {
    const { appendMessage } = await stubLongHistory(page)
    let attemptedClientID: string | undefined
    // Stop SSE reconnects so the message arrives through the manual refresh.
    await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))
    await page.route('**/api/conversations/1/messages', (route) => {
      if (route.request().method() !== 'POST') return route.fallback()

      attemptedClientID = route.request().postDataJSON().client_message_id
      return route.fulfill({ status: 500 })
    })

    await page.goto('/')
    await page.getByRole('button', { name: 'Борис', exact: true }).click()

    const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
    const history = page.getByRole('region', { name: 'История сообщений' })
    const refreshedMessage = history.getByText(text, { exact: true })
    const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
    const refresh = page.getByRole('button', { name: 'Обновить историю', exact: true })

    await composer.fill(draftAfterSendError)
    await page.getByRole('button', { name: 'Отправить', exact: true }).click()
    await expect(sendError).toBeVisible()
    await expect(refreshedMessage).toHaveCount(0)

    expect(attemptedClientID).toBeDefined()
    appendMessage(text, sender, sameClientID ? attemptedClientID : undefined)
    await refresh.click()

    await expect(refreshedMessage).toBeVisible()
    await expect(refresh).toBeEnabled()
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(draftAfterSendError)
  })
}

test('preserves the draft when the same outgoing text was already in history before sending', async ({ page }) => {
  const { appendMessage } = await stubLongHistory(page)
  const draft = 'Сообщение, которое я уже отправлял'
  const olderMessage = appendMessage(draft, { sender_user_id: 1, sender_username: 'alice' })
  // Stop SSE reconnects so the catch-up response comes from the manual refresh.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))
  await page.route('**/api/conversations/1/messages', (route) => {
    if (route.request().method() !== 'POST') return route.fallback()

    return route.fulfill({ status: 500 })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const history = page.getByRole('region', { name: 'История сообщений' })
  const existingMessage = history.getByText(draft, { exact: true })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
  const refresh = page.getByRole('button', { name: 'Обновить историю', exact: true })

  await expect(existingMessage).toBeVisible()
  await composer.fill(draft)
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(sendError).toBeVisible()

  const [response] = await Promise.all([page.waitForResponse(isCatchUp), refresh.click()])
  expect(new URL(response.url()).searchParams.get('after_id')).toBe(String(olderMessage.id))
  await expect(refresh).toBeEnabled()
  await expect(existingMessage).toHaveCount(1)
  await expect(sendError).toBeVisible()
  await expect(composer).toHaveValue(draft)
})

test('clears the draft when a history refresh recovers the sent message among other messages', async ({ page }) => {
  const { appendMessage, appendIncomingMessage } = await stubLongHistory(page)
  const before = 'Входящее перед сохранённым сообщением'
  const after = 'Другое исходящее после сохранённого сообщения'
  const sender = { sender_user_id: 1, sender_username: 'alice' }
  // Stop SSE reconnects so the messages arrive together through the manual refresh.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))
  await page.route('**/api/conversations/1/messages', (route) => {
    const request = route.request()
    if (request.method() !== 'POST') return route.fallback()

    appendIncomingMessage(before)
    const body = request.postDataJSON()
    appendMessage(body.text, sender, body.client_message_id)
    appendMessage(after, sender)
    return route.fulfill({ status: 500 })
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const draft = 'Сообщение, сохранённое до ошибки отправки'
  const history = page.getByRole('region', { name: 'История сообщений' })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })

  await composer.fill(draft)
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(sendError).toBeVisible()
  await expect(composer).toHaveValue(draft)

  await page.getByRole('button', { name: 'Обновить историю', exact: true }).click()

  await expect(history.getByText(before, { exact: true })).toBeVisible()
  await expect(history.getByText(draft, { exact: true })).toBeVisible()
  await expect(history.getByText(after, { exact: true })).toBeVisible()
  await expect(composer).toHaveValue('')
  await expect(sendError).toHaveCount(0)
})

async function stubPaginatedSendRecovery(
  page: Page,
  handleSecondPage: (route: Route) => Promise<void>,
  savedMessagePage: 'first' | 'second' = 'second',
) {
  const { appendMessage, appendIncomingMessage } = await stubLongHistory(page)
  const otherText = 'Другое сообщение из обновления истории'
  let firstMessage: ReturnType<typeof appendIncomingMessage> | undefined
  // Stop SSE reconnects so only manual refreshes request the history pages.
  await page.route('**/api/conversations/1/events', (route) => route.fulfill({ status: 204 }))
  await page.route((url) => url.pathname === '/api/conversations/1/messages', async (route) => {
    const request = route.request()
    if (request.method() === 'POST') {
      const body = request.postDataJSON()
      const storeSentMessage = () =>
        appendMessage(body.text, { sender_user_id: 1, sender_username: 'alice' }, body.client_message_id)
      if (savedMessagePage === 'first') {
        firstMessage = storeSentMessage()
        appendIncomingMessage(otherText)
      } else {
        firstMessage = appendIncomingMessage(otherText)
        storeSentMessage()
      }
      return route.fulfill({ status: 500 })
    }

    const afterId = new URL(request.url()).searchParams.get('after_id')
    if (afterId === null || !firstMessage) return route.fallback()
    if (afterId === String(firstMessage.id - 1)) {
      return route.fulfill({ json: { messages: [firstMessage], next_cursor: firstMessage.id } })
    }

    expect(afterId).toBe(String(firstMessage.id))
    return handleSecondPage(route)
  })

  return otherText
}

test('clears the draft when the sent message arrives on the second history refresh page', async ({ page }) => {
  let releaseSecondPage!: () => void
  const secondPageReady = new Promise<void>((resolve) => { releaseSecondPage = resolve })
  const firstText = await stubPaginatedSendRecovery(page, async (route) => {
    await secondPageReady
    return route.fallback()
  })

  await page.goto('/')
  await page.getByRole('button', { name: 'Борис', exact: true }).click()

  const draft = 'Сохранённое сообщение со второй страницы'
  const history = page.getByRole('region', { name: 'История сообщений' })
  const savedMessage = history.getByText(draft, { exact: true })
  const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
  const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })

  await composer.fill(draft)
  await page.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(sendError).toBeVisible()

  try {
    await page.getByRole('button', { name: 'Обновить историю', exact: true }).click()
    await expect(history.getByText(firstText, { exact: true })).toBeVisible()
    await expect(savedMessage).toHaveCount(0)
    await expect(composer).toHaveValue(draft)
  } finally {
    releaseSecondPage()
  }

  await expect(savedMessage).toBeVisible()
  await expect(composer).toHaveValue('')
  await expect(sendError).toHaveCount(0)
})

for (const { scenario, savedMessagePage, editedDraft, editDuringRequest, secondPageFailures } of [
  {
    scenario: 'clears the draft after retrying a failed second page when the sent message is already visible',
    savedMessagePage: 'first',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 1,
  },
  {
    scenario: 'clears the draft after recovering the sent message on retry of the second page',
    savedMessagePage: 'second',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 1,
  },
  {
    scenario: 'preserves an edited draft after retrying a failed second history page',
    savedMessagePage: 'first',
    editedDraft: 'Новый черновик после ошибки второй страницы',
    editDuringRequest: undefined,
    secondPageFailures: 1,
  },
  {
    scenario: 'preserves edits made while retrying the second history page',
    savedMessagePage: 'first',
    editedDraft: 'Новый черновик во время повтора обновления',
    editDuringRequest: 2,
    secondPageFailures: 1,
  },
  {
    scenario: 'preserves an edited draft and allows another retry when the second history page fails again',
    savedMessagePage: 'first',
    editedDraft: 'Изменённый черновик после повторного сбоя',
    editDuringRequest: 2,
    secondPageFailures: 2,
  },
  {
    scenario: 'clears an unchanged draft after two failed requests for the second history page',
    savedMessagePage: 'first',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 2,
  },
  {
    scenario: 'preserves edits made during the third refresh after two failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: 'Новый черновик во время третьей попытки обновления',
    editDuringRequest: 3,
    secondPageFailures: 2,
  },
  {
    scenario: 'preserves an edited draft and allows another retry after the third history refresh fails',
    savedMessagePage: 'first',
    editedDraft: 'Черновик, изменённый во время третьей попытки',
    editDuringRequest: 3,
    secondPageFailures: 3,
  },
  {
    scenario: 'clears an unchanged draft on the fourth refresh after three failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 3,
  },
  {
    scenario: 'preserves edits made during the fourth refresh after three failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: 'Новый черновик во время четвёртой попытки обновления',
    editDuringRequest: 4,
    secondPageFailures: 3,
  },
  {
    scenario: 'preserves an edited draft and allows another retry after the fourth history refresh fails',
    savedMessagePage: 'first',
    editedDraft: 'Черновик, изменённый во время четвёртой попытки',
    editDuringRequest: 4,
    secondPageFailures: 4,
  },
  {
    scenario: 'clears an unchanged draft on the fifth refresh after four failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 4,
  },
  {
    scenario: 'preserves edits made during the fifth refresh after four failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: 'Новый черновик во время пятой попытки обновления',
    editDuringRequest: 5,
    secondPageFailures: 4,
  },
  {
    scenario: 'preserves an edited draft and allows another retry after the fifth history refresh fails',
    savedMessagePage: 'first',
    editedDraft: 'Черновик, изменённый во время пятой попытки',
    editDuringRequest: 5,
    secondPageFailures: 5,
  },
  {
    scenario: 'clears an unchanged draft on the sixth refresh after five failures on the second history page',
    savedMessagePage: 'first',
    editedDraft: undefined,
    editDuringRequest: undefined,
    secondPageFailures: 5,
  },
] as const) {
  test(scenario, async ({ page }) => {
    let secondPageRequests = 0
    let releaseResponse!: () => void
    const responseReady = new Promise<void>((resolve) => { releaseResponse = resolve })
    const otherText = await stubPaginatedSendRecovery(page, async (route) => {
      const requestNumber = ++secondPageRequests
      if (requestNumber === editDuringRequest) await responseReady

      if (requestNumber <= secondPageFailures) return route.fulfill({ status: 500 })

      return route.fallback()
    }, savedMessagePage)

    await page.goto('/')
    await page.getByRole('button', { name: 'Борис', exact: true }).click()

    const draft = 'Сообщение, сохранённое до ошибки отправки'
    const history = page.getByRole('region', { name: 'История сообщений' })
    const otherMessage = history.getByText(otherText, { exact: true })
    const savedMessage = history.getByText(draft, { exact: true })
    const [firstMessage, secondMessage] = savedMessagePage === 'first'
      ? [savedMessage, otherMessage]
      : [otherMessage, savedMessage]
    const composer = page.getByRole('textbox', { name: 'Сообщение', exact: true })
    const sendError = page.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
    const refreshError = history.getByRole('alert').filter({ hasText: 'Не удалось загрузить новые сообщения.' })
    const refresh = page.getByRole('button', { name: 'Обновить историю', exact: true })

    await composer.fill(draft)
    await page.getByRole('button', { name: 'Отправить', exact: true }).click()
    await expect(sendError).toBeVisible()

    await refresh.click()
    await expect(firstMessage).toBeVisible()
    await expect(refreshError).toBeVisible()
    await expect(secondMessage).toHaveCount(0)
    await expect(composer).toHaveValue(draft)
    await expect(refresh).toBeEnabled()

    let currentDraft = draft
    if (editedDraft !== undefined && editDuringRequest === undefined) {
      await composer.fill(editedDraft)
      currentDraft = editedDraft
    }

    for (let requestNumber = 2; requestNumber <= secondPageFailures + 1; requestNumber += 1) {
      const editWhilePending = requestNumber === editDuringRequest
      try {
        await refresh.click()
        if (editWhilePending && editedDraft !== undefined) {
          await expect.poll(() => secondPageRequests).toBe(requestNumber)
          await expect(refresh).toBeDisabled()
          await expect(refreshError).toHaveCount(0)
          await expect(secondMessage).toHaveCount(0)
          await expect(composer).toHaveValue(currentDraft)
          await composer.fill(editedDraft)
          currentDraft = editedDraft
        }
      } finally {
        if (editWhilePending) releaseResponse()
      }

      if (requestNumber <= secondPageFailures) {
        await expect(refreshError).toBeVisible()
        await expect(sendError).toBeVisible()
        await expect(secondMessage).toHaveCount(0)
        await expect(composer).toHaveValue(currentDraft)
        await expect(refresh).toBeEnabled()
      }
    }

    await expect(secondMessage).toBeVisible()
    await expect(firstMessage).toHaveCount(1)
    await expect(refreshError).toHaveCount(0)
    await expect(sendError).toHaveCount(0)
    await expect(composer).toHaveValue(editedDraft ?? '')
    expect(secondPageRequests).toBe(secondPageFailures + 1)
  })
}
