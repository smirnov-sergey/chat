import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import type { Notification } from '../src/modules/notifications/api'
import { registerUser } from './support/chat'

const viewport = { width: 320, height: 800 }
const ownership = {
  id: 2,
  conversation_id: 1,
  conversation_message_id: null,
  kind: 'group_transfer_ownership',
  read_at: null,
  created_at: '2026-12-15T10:00:00Z',
} satisfies Notification
const invitation = {
  ...ownership,
  id: 1,
  kind: 'group_invitation',
  read_at: ownership.created_at,
} satisfies Notification

test.use({ viewport })

test('keeps notification actions usable on a narrow screen', async ({ page }) => {
  await page.route((url) => url.pathname === '/api/notifications', (route) => {
    const url = new URL(route.request().url())
    const nextPage = url.searchParams.has('before_id')
    return route.fulfill({
      json: nextPage
        ? { notifications: [invitation], next_cursor: null }
        : { notifications: [ownership], next_cursor: { id: ownership.id, created_at: ownership.created_at } },
    })
  })
  await page.route('**/api/notifications/2/read', (route) => route.fulfill({ status: 204 }))

  await registerUser(page, `notice_${randomBytes(8).toString('hex')}`, 'Алиса')
  await page.getByRole('button', { name: 'Уведомления', exact: true }).click()

  const panel = page.getByRole('region', { name: 'Уведомления' })
  const item = panel.getByRole('listitem').filter({ hasText: 'Вам передали владение группой' })
  const markRead = item.getByRole('button', { name: 'Отметить прочитанным' })
  const loadMore = panel.getByRole('button', { name: 'Загрузить ещё' })
  await expect(markRead).toHaveCSS('min-height', '44px')
  await expect(loadMore).toHaveCSS('min-height', '44px')
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth))
    .toBeLessThanOrEqual(viewport.width)

  await markRead.click()
  await expect(item.getByText('Прочитано', { exact: true })).toBeVisible()
  await loadMore.click()
  await expect(panel.getByText('Приглашение в группу', { exact: true })).toBeVisible()
  await expect(item).toBeVisible()
  await expect(loadMore).toHaveCount(0)
})
