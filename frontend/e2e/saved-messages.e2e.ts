import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { narrowViewport, registerUser, sendMessage } from './support/chat'

test.use({ viewport: narrowViewport })

test('saved messages remain available after reloading the page', async ({ page }) => {
  const username = `saved_${randomBytes(8).toString('hex')}`
  const note = 'Заметка для себя'
  await registerUser(page, username, 'Алиса')

  const conversations = page.getByRole('region', { name: 'Переписки', exact: true })
  const createSavedMessages = conversations.getByRole('button', {
    name: 'Открыть «Избранное»',
    exact: true,
  })
  await createSavedMessages.click()

  const history = page.getByRole('region', { name: 'Избранное', exact: true })
  await sendMessage(history, note)

  await page.reload()
  await expect(page.getByText(`Вы вошли как ${username}`, { exact: true })).toBeVisible()
  const savedMessages = conversations.getByRole('button', { name: 'Избранное', exact: true })
  await expect(savedMessages).toHaveCount(1)
  await expect(createSavedMessages).toHaveCount(0)
  await savedMessages.click()

  await expect(history.getByText(note, { exact: true })).toBeVisible()
})
