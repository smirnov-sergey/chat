import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { registerUser } from './support/chat'

const viewport = { width: 320, height: 800 }
// A 1×1 PNG keeps the browser test independent of local files.
const photo = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGPQSPMFAAGVANymAmfyAAAAAElFTkSuQmCC',
  'base64',
)

test.use({ viewport })

test('keeps profile actions usable on a narrow screen', async ({ page }) => {
  const username = `profile_${randomBytes(8).toString('hex')}`
  const displayName = 'Александр'.repeat(8)
  await registerUser(page, username, displayName)
  await page.getByRole('button', { name: 'Профиль', exact: true }).click()

  const profile = page.getByRole('region', { name: 'Мой профиль' })
  await expect(profile.getByText(displayName, { exact: true })).toBeVisible()
  await profile.getByLabel('Новое фото профиля').setInputFiles({
    name: 'новое-фото-профиля-с-длинным-именем.png',
    mimeType: 'image/png',
    buffer: photo,
  })
  const upload = profile.getByRole('button', { name: 'Загрузить фото', exact: true })
  await expect(upload).toHaveCSS('min-height', '44px')
  await upload.click()
  const image = profile.getByRole('img', { name: 'Фото профиля' })
  await expect(image).toBeVisible()

  await profile.getByRole('button', { name: 'Удалить фото', exact: true }).click()
  const confirmation = profile.getByRole('button', { name: 'Подтвердить удаление', exact: true })
  await expect(confirmation).toBeVisible()
  await expect(confirmation).toHaveCSS('min-height', '44px')
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth))
    .toBeLessThanOrEqual(viewport.width)

  await profile.getByRole('button', { name: 'Отмена', exact: true }).click()
  await expect(confirmation).toHaveCount(0)
  await expect(image).toBeVisible()
})
