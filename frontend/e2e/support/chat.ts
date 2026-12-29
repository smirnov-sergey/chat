import { setTimeout as delay } from 'node:timers/promises'
import { expect, test, type Locator, type Page } from '@playwright/test'

export const narrowViewport = { width: 360, height: 800 }
const testPassword = 'example password for browser test'

export async function registerUser(page: Page, username: string, name: string) {
  await page.goto('/')
  await page.getByRole('button', { name: 'Создать аккаунт' }).click()
  await page.getByLabel('Имя пользователя', { exact: true }).fill(username)
  await page.getByLabel('Отображаемое имя', { exact: true }).fill(name)
  await page.getByLabel('Пароль', { exact: true }).fill(testPassword)
  const submit = page.getByRole('button', { name: 'Зарегистрироваться' })
  async function submitRegistration() {
    const [response] = await Promise.all([
      page.waitForResponse((response) =>
        response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/auth/register',
      ),
      submit.click(),
    ])
    return response
  }

  let response = await submitRegistration()
  if (response.status() === 429) {
    const retryAfter = Number(response.headers()['retry-after'])
    if (Number.isSafeInteger(retryAfter) && retryAfter > 0) {
      const delayMs = retryAfter * 1000
      test.setTimeout(test.info().timeout + delayMs)
      await delay(delayMs)
      response = await submitRegistration()
    }
  }
  expect(response.status(), `Registration failed for ${username}`).toBe(201)
  await expect(page.getByText(`Вы вошли как ${username}`, { exact: true })).toBeVisible()
}

export async function signIn(page: Page, username: string) {
  await page.getByLabel('Имя пользователя', { exact: true }).fill(username)
  await page.getByLabel('Пароль', { exact: true }).fill(testPassword)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.getByText(`Вы вошли как ${username}`, { exact: true })).toBeVisible()
}

export async function sendMessage(history: Locator, text: string) {
  await history.getByLabel('Сообщение', { exact: true }).fill(text)
  await history.getByRole('button', { name: 'Отправить', exact: true }).click()
  await expect(history.getByText(text, { exact: true })).toBeVisible()
}

export async function editCaption(message: Locator, conversation: Locator, caption: string) {
  await message.getByRole('button', { name: 'Редактировать сообщение', exact: true }).click()
  const dialog = conversation.getByRole('dialog', { name: 'Редактировать сообщение', exact: true })
  await dialog.getByLabel('Подпись (необязательно)', { exact: true }).fill(caption)
  await dialog.getByRole('button', { name: 'Сохранить', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(message.locator('.message-edited-indicator')).toHaveText('изменено')
  if (caption === '') {
    await expect(message.locator('.message-text')).toHaveCount(0)
  } else {
    await expect(message.locator('.message-text')).toHaveText(caption)
  }
}
