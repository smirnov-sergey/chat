import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { narrowViewport, registerUser } from './support/chat'

test('finds a user by login prefix and starts a direct dialogue with the keyboard', async ({ page, browser, baseURL }) => {
  test.setTimeout(60_000)
  const prefix = `search_${randomBytes(8).toString('hex')}`
  const currentUsername = `${prefix}_owner`
  const firstUsername = `${prefix}_a`
  const secondUsername = `${prefix}_b`
  const firstContext = await browser.newContext({ baseURL })
  const secondContext = await browser.newContext({ baseURL })

  try {
    const first = await firstContext.newPage()
    const second = await secondContext.newPage()
    await registerUser(page, currentUsername, 'Алиса')
    await registerUser(first, firstUsername, 'Борис')
    await registerUser(second, secondUsername, 'Пётр')

    const searchQueries: string[] = []
    let directRequests = 0
    page.on('request', (request) => {
      const url = new URL(request.url())
      if (request.method() === 'GET' && url.pathname === '/api/users/search') {
        searchQueries.push(url.searchParams.get('q') ?? '')
      }
      if (request.method() === 'POST' && url.pathname === '/api/conversations/direct') {
        directRequests++
      }
    })

    await page.getByText('Новый диалог', { exact: true }).click()
    const form = page.getByRole('form', { name: 'Начать прямой диалог', exact: true })
    const field = form.getByRole('combobox', { name: 'Имя пользователя собеседника' })
    const options = form.getByRole('option')
    await field.fill('ab')
    await expect(options).toHaveCount(0)
    await field.fill(` ${prefix.toUpperCase()} `)
    await expect(options).toHaveCount(2)
    await expect(options.nth(0)).toContainText(firstUsername)
    await expect(options.nth(0)).toContainText('Борис')
    await expect(options.nth(1)).toContainText(secondUsername)
    await expect(options.nth(1)).toContainText('Пётр')
    await expect(options.filter({ hasText: currentUsername })).toHaveCount(0)
    expect(searchQueries).toEqual([prefix])

    await field.press('Escape')
    await expect(form.getByRole('listbox')).toHaveCount(0)
    await field.fill(`${prefix}_`)
    await expect(options).toHaveCount(2)
    await field.press('ArrowDown')
    await field.press('ArrowDown')
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true')
    await field.press('Enter')
    await expect(field).toHaveValue(secondUsername)
    await expect(form.getByRole('listbox')).toHaveCount(0)
    expect(directRequests).toBe(0)

    await form.getByRole('button', { name: 'Начать диалог', exact: true }).click()
    const list = page.getByRole('region', { name: 'Переписки', exact: true })
    await expect(list.getByRole('button', { name: 'Пётр', exact: true })).toBeVisible()
    expect(directRequests).toBe(1)
    await expect(field).toHaveValue('')
  } finally {
    await firstContext.close()
    await secondContext.close()
  }
})

test('selects group invitees and invites another user on a narrow screen', async ({ page: owner, browser, baseURL }) => {
  test.setTimeout(60_000)
  await owner.setViewportSize({ width: 320, height: narrowViewport.height })
  const prefix = `group_${randomBytes(8).toString('hex')}`
  const firstUsername = `${prefix}_a`
  const secondUsername = `${prefix}_b`
  const groupName = 'Группа поиска'
  const firstContext = await browser.newContext({ baseURL })
  const secondContext = await browser.newContext({ baseURL })

  try {
    const first = await firstContext.newPage()
    const second = await secondContext.newPage()
    await registerUser(owner, `${prefix}_owner`, 'Алиса')
    await registerUser(first, firstUsername, 'Борис')
    await registerUser(second, secondUsername, 'Пётр')

    await owner.getByText('Новая группа', { exact: true }).click()
    const createForm = owner.getByRole('form', { name: 'Новая группа', exact: true })
    await createForm.getByLabel('Название группы').fill(groupName)
    const field = createForm.getByRole('combobox', { name: 'Имена пользователей для приглашения' })
    const options = createForm.getByRole('option')
    const selected = createForm.getByRole('list', { name: 'Выбранные пользователи' })

    await field.fill(prefix)
    await expect(options).toHaveCount(2)
    await expect.poll(() => owner.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    await options.getByText(firstUsername, { exact: true }).click()
    await expect(selected.getByText(firstUsername, { exact: true })).toBeVisible()
    await expect(field).toHaveValue('')

    await field.fill(prefix)
    await expect(options).toHaveCount(1)
    await expect(options.first()).toContainText(secondUsername)
    await options.getByText(secondUsername, { exact: true }).click()
    await expect(selected.getByRole('listitem')).toHaveCount(2)
    await expect.poll(() => owner.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    await selected.getByRole('button', { name: `Удалить ${secondUsername}`, exact: true }).click()
    await expect(selected.getByRole('listitem')).toHaveCount(1)

    await createForm.getByRole('button', { name: 'Создать группу', exact: true }).click()
    await expect(owner.getByRole('region', { name: groupName, exact: true })).toBeVisible()
    const firstInvitation = first.getByRole('button', { name: `Принять приглашение в «${groupName}»`, exact: true })
    await first.reload()
    await expect(firstInvitation).toBeVisible()
    await firstInvitation.click()
    await expect(firstInvitation).toHaveCount(0)
    const pending = await second.request.get('/api/conversations/invitations')
    expect(pending.ok()).toBe(true)
    expect(await pending.json()).toEqual([])

    const settings = owner.getByRole('region', { name: 'Настройки группы' })
    const inviteForm = settings.getByRole('form', { name: 'Пригласить в группу', exact: true })
    const inviteField = inviteForm.getByRole('combobox', { name: 'Имена пользователей' })
    await inviteField.fill(secondUsername)
    const inviteOption = inviteForm.getByRole('option').getByText(secondUsername, { exact: true })
    await expect(inviteOption).toBeVisible()
    await expect.poll(() => owner.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    await inviteOption.click()
    await expect(inviteForm.getByRole('list', { name: 'Выбранные пользователи' }).getByText(secondUsername, { exact: true })).toBeVisible()
    await inviteForm.getByRole('button', { name: 'Пригласить', exact: true }).click()
    await expect(settings.getByText('Запрос на приглашение обработан.', { exact: true })).toBeVisible()
    await expect(inviteForm.getByRole('list', { name: 'Выбранные пользователи' })).toHaveCount(0)

    await second.reload()
    const secondInvitation = second.getByRole('button', { name: `Принять приглашение в «${groupName}»`, exact: true })
    await expect(secondInvitation).toBeVisible()
    await secondInvitation.click()
    await expect(secondInvitation).toHaveCount(0)
    await settings.getByRole('button', { name: 'Показать участников', exact: true }).click()
    await expect(settings.getByText(firstUsername, { exact: true })).toBeVisible()
    await expect(settings.getByText(secondUsername, { exact: true })).toBeVisible()
  } finally {
    await firstContext.close()
    await secondContext.close()
  }
})
