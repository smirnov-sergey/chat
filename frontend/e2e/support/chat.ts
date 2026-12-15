import { expect, type Locator, type Page } from '@playwright/test'

export const narrowViewport = { width: 360, height: 800 }
const testPassword = 'example password for browser test'

export async function registerUser(page: Page, username: string, name: string) {
  await page.goto('/')
  await page.getByRole('button', { name: 'Создать аккаунт' }).click()
  await page.getByLabel('Имя пользователя', { exact: true }).fill(username)
  await page.getByLabel('Отображаемое имя', { exact: true }).fill(name)
  await page.getByLabel('Пароль', { exact: true }).fill(testPassword)
  await page.getByRole('button', { name: 'Зарегистрироваться' }).click()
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
