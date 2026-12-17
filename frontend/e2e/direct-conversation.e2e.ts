import { randomBytes } from 'node:crypto'
import { expect, test, type Response } from '@playwright/test'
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
    await expect(borisHistory.locator('form')).toHaveCSS('position', 'sticky')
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
