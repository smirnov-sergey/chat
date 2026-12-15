import { randomBytes } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'

async function register(page: Page, username: string, name: string) {
  await page.goto('/')
  await page.getByRole('button', { name: 'Создать аккаунт' }).click()
  await page.getByLabel('Имя пользователя', { exact: true }).fill(username)
  await page.getByLabel('Отображаемое имя', { exact: true }).fill(name)
  await page.getByLabel('Пароль', { exact: true }).fill('example password for browser test')
  await page.getByRole('button', { name: 'Зарегистрироваться' }).click()
  await expect(page.getByText(`Вы вошли как ${username}`, { exact: true })).toBeVisible()
}

test('one user sends a direct message and another reads it', async ({ page: alice, browser, baseURL }) => {
  const suffix = randomBytes(8).toString('hex')
  const aliceUsername = `alice_${suffix}`
  const borisUsername = `boris_${suffix}`
  const message = 'Привет, Борис!'
  const borisContext = await browser.newContext({ baseURL })

  try {
    const boris = await borisContext.newPage()
    await register(alice, aliceUsername, 'Алиса')
    await register(boris, borisUsername, 'Борис')

    await alice.getByLabel('Имя пользователя собеседника').fill(borisUsername)
    await alice.getByRole('button', { name: 'Начать диалог' }).click()
    await alice.getByRole('button', { name: 'Борис', exact: true }).click()

    const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
    await aliceHistory.getByLabel('Сообщение', { exact: true }).fill(message)
    await aliceHistory.getByRole('button', { name: 'Отправить', exact: true }).click()
    await expect(aliceHistory.getByText(message, { exact: true })).toBeVisible()

    await boris.reload()
    await expect(boris.getByText(`Вы вошли как ${borisUsername}`, { exact: true })).toBeVisible()
    await boris.getByRole('button', { name: 'Алиса', exact: true }).click()

    const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
    await expect(borisHistory.getByText(message, { exact: true })).toBeVisible()
  } finally {
    await borisContext.close()
  }
})
