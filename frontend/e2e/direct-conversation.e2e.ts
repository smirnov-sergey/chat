import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { registerUser, sendMessage } from './support/chat'

test('one user sends a direct message and another reads it', async ({ page: alice, browser, baseURL }) => {
  const suffix = randomBytes(8).toString('hex')
  const aliceUsername = `alice_${suffix}`
  const borisUsername = `boris_${suffix}`
  const message = 'Привет, Борис!'
  const borisContext = await browser.newContext({ baseURL })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, aliceUsername, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')

    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог' }).click()
    await alice.getByRole('button', { name: 'Борис', exact: true }).click()

    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    await sendMessage(aliceHistory, message)

    await boris.reload()
    await expect(boris.getByText(`Вы вошли как ${borisUsername}`, { exact: true })).toBeVisible()
    await boris.getByRole('button', { name: 'Алиса', exact: true }).click()

    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    await expect(borisHistory.getByText(message, { exact: true })).toBeVisible()
  } finally {
    await borisContext.close()
  }
})
