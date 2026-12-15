import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { narrowViewport, registerUser, sendMessage } from './support/chat'

test('one user sends a direct message and another reads it', async ({ page: alice, browser, baseURL }) => {
  const suffix = randomBytes(8).toString('hex')
  const aliceUsername = `alice_${suffix}`
  const borisUsername = `boris_${suffix}`
  const message = 'Привет, Борис!'
  const borisContext = await browser.newContext({ baseURL, viewport: narrowViewport })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, aliceUsername, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')

    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог' }).click()
    await alice.getByRole('button', { name: 'Борис', exact: true }).click()

    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    await expect(alice.getByRole('region', { name: 'Переписки', exact: true })).toBeVisible()
    await expect(aliceHistory).toBeVisible()
    await sendMessage(aliceHistory, message)

    await boris.reload()
    await expect(boris.getByText(`Вы вошли как ${borisUsername}`, { exact: true })).toBeVisible()
    const borisList = boris.getByRole('region', { name: 'Переписки', exact: true })
    const aliceConversation = borisList.getByRole('button', { name: 'Алиса', exact: true })
    await expect(aliceConversation).toBeVisible()
    await boris.getByRole('button', { name: 'Выйти', exact: true }).focus()
    await boris.keyboard.press('Tab')
    await expect(aliceConversation).toBeFocused()
    await boris.keyboard.press('Enter')

    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    await expect(borisHistory.getByText(message, { exact: true })).toBeVisible()
    await expect(borisList).toBeHidden()
    const back = boris.getByRole('button', { name: 'К списку переписок', exact: true })
    await expect(back).toBeFocused()
    await boris.keyboard.press('Enter')

    await expect(borisHistory).toBeHidden()
    await expect(borisList.getByRole('heading', { name: 'Переписки', exact: true })).toBeFocused()
    await boris.keyboard.press('Tab')
    await expect(aliceConversation).toBeFocused()
    await expect
      .poll(() => boris.evaluate(() => document.documentElement.scrollWidth))
      .toBeLessThanOrEqual(narrowViewport.width)
  } finally {
    await borisContext.close()
  }
})
