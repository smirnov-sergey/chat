import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { narrowViewport, registerUser, sendMessage } from './support/chat'

test('group members exchange messages after the invitation is accepted', async ({
  page: owner,
  browser,
  baseURL,
}) => {
  const suffix = randomBytes(8).toString('hex')
  const ownerUsername = `alice_${suffix}`
  const inviteeUsername = `boris_${suffix}`
  const groupName = 'Команда'
  const ownerMessage = 'Добро пожаловать в группу!'
  const inviteeMessage = 'Спасибо за приглашение!'
  const inviteeContext = await browser.newContext({ baseURL, viewport: narrowViewport })

  try {
    const invitee = await inviteeContext.newPage()
    await registerUser(owner, ownerUsername, 'Алиса')
    await registerUser(invitee, inviteeUsername, 'Борис')

    await owner.getByText('Новая группа', { exact: true }).click()
    const groupForm = owner.getByRole('form', { name: 'Новая группа', exact: true })
    await groupForm.getByLabel('Название группы').fill(groupName)
    await groupForm.getByLabel('Имена пользователей для приглашения').fill(inviteeUsername)
    await groupForm.getByRole('option').getByText(inviteeUsername, { exact: true }).click()
    await groupForm.getByRole('button', { name: 'Создать группу' }).click()

    const ownerHistory = owner.getByRole('region', { name: groupName, exact: true })
    await expect(ownerHistory).toBeVisible()

    await invitee.reload()
    const invitation = invitee
      .getByRole('region', { name: 'Приглашения в группы', exact: true })
      .getByRole('button', { name: `Принять приглашение в «${groupName}»`, exact: true })
    await expect(invitation).toBeVisible()
    await invitation.focus()
    await invitee.keyboard.press('Space')
    await expect(invitation).toHaveCount(0)

    const inviteeList = invitee.getByRole('region', { name: 'Переписки', exact: true })
    const inviteeGroup = inviteeList.getByRole('button', { name: groupName, exact: true })
    await expect(inviteeGroup).toBeVisible()
    await sendMessage(ownerHistory, ownerMessage)

    await invitee.reload()
    await expect(inviteeGroup).toBeVisible()
    await inviteeGroup.focus()
    await invitee.keyboard.press('Enter')
    const inviteeHistory = invitee.getByRole('region', { name: groupName, exact: true })
    await expect(inviteeHistory.getByRole('listitem').filter({ hasText: ownerMessage })
      .getByText(ownerUsername, { exact: true })).toBeVisible()
    await expect(inviteeList).toBeHidden()
    await sendMessage(inviteeHistory, inviteeMessage)

    await owner.reload()
    await owner
      .getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
      .click()
    await expect(ownerHistory.getByRole('listitem').filter({ hasText: inviteeMessage })
      .getByText(inviteeUsername, { exact: true })).toBeVisible()

    await owner.setViewportSize({ width: 320, height: narrowViewport.height })
    const settings = owner.getByRole('region', { name: 'Настройки группы' })
    await settings.getByRole('button', { name: 'Показать участников', exact: true }).click()
    await settings.getByRole('button', { name: `Исключить ${inviteeUsername}`, exact: true }).click()
    const confirmRemoval = settings.getByRole('button', { name: 'Подтвердить исключение', exact: true })
    await expect(confirmRemoval).toHaveCSS('min-height', '44px')
    await expect
      .poll(() => owner.evaluate(() => document.documentElement.scrollWidth))
      .toBeLessThanOrEqual(320)
    await settings.getByRole('button', { name: 'Отмена', exact: true }).click()
    await expect(confirmRemoval).toHaveCount(0)
  } finally {
    await inviteeContext.close()
  }
})

test('updates group read receipts and the open readers list as members read and leave', async ({
  page: owner,
  browser,
  baseURL,
}) => {
  const suffix = randomBytes(8).toString('hex')
  const firstUsername = `boris_${suffix}`
  const secondUsername = `petr_${suffix}`
  const groupName = 'Чтение в группе'
  const text = 'Сообщение для двух участников'
  const firstContext = await browser.newContext({ baseURL, viewport: narrowViewport })
  const secondContext = await browser.newContext({ baseURL, viewport: narrowViewport })

  try {
    const first = await firstContext.newPage()
    const second = await secondContext.newPage()
    await registerUser(owner, `alice_${suffix}`, 'Алиса')
    await registerUser(first, firstUsername, 'Борис')
    await registerUser(second, secondUsername, 'Пётр')

    await owner.getByText('Новая группа', { exact: true }).click()
    const groupForm = owner.getByRole('form', { name: 'Новая группа', exact: true })
    await groupForm.getByLabel('Название группы').fill(groupName)
    await groupForm.getByLabel('Имена пользователей для приглашения').fill(firstUsername)
    await groupForm.getByRole('option').getByText(firstUsername, { exact: true }).click()
    await groupForm.getByLabel('Имена пользователей для приглашения').fill(secondUsername)
    await groupForm.getByRole('option').getByText(secondUsername, { exact: true }).click()
    await groupForm.getByRole('button', { name: 'Создать группу' }).click()
    const ownerHistory = owner.getByRole('region', { name: groupName, exact: true })
    const ownerRow = owner.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
    await expect(ownerHistory).toBeVisible()

    for (const reader of [first, second]) {
      await reader.reload()
      const invitation = reader.getByRole('region', { name: 'Приглашения в группы', exact: true })
        .getByRole('button', { name: `Принять приглашение в «${groupName}»`, exact: true })
      await invitation.click()
      await expect(invitation).toHaveCount(0)
    }
    const firstRow = first.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
    const secondRow = second.getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
    await expect(firstRow).toBeVisible()
    await expect(secondRow).toBeVisible()

    await sendMessage(ownerHistory, text)
    const sent = ownerHistory.locator('.message-outgoing').filter({ hasText: text })
    const readersButton = sent.locator('.message-readers-button')
    const receipt = sent.locator('.message-read-receipt')
    const readers = sent.getByRole('region', { name: 'Прочитали', exact: true })
    const readerNames = readers.locator('.reader-list li')
    await expect(receipt).toHaveText('✓')
    await expect(ownerRow.locator('.message-read-receipt')).toHaveText('✓')
    await expect(firstRow.getByText(text, { exact: true })).toBeVisible()
    await expect(secondRow.getByText(text, { exact: true })).toBeVisible()
    await expect(firstRow.locator('.message-read-receipt')).toHaveCount(0)
    await expect(secondRow.locator('.message-read-receipt')).toHaveCount(0)

    await readersButton.focus()
    await owner.keyboard.press('Enter')
    await expect(readersButton).toHaveAttribute('aria-expanded', 'true')
    await expect(readers.getByRole('status')).toHaveText('Пока никто не прочитал.')
    await ownerHistory.getByLabel('Сообщение', { exact: true }).fill('Сохранённый черновик')

    await firstRow.click()
    const firstHistory = first.getByRole('region', { name: groupName, exact: true })
    await expect(firstHistory.getByText(text, { exact: true })).toBeInViewport()
    await expect(firstHistory.locator('.message-readers-button')).toHaveCount(0)
    await expect(receipt).toHaveText('✓✓')
    await expect(ownerRow.locator('.message-read-receipt')).toHaveText('✓✓')
    await expect(readerNames).toHaveText([firstUsername])

    // The second participant reads the same message, so only the readers list changes.
    await secondRow.click()
    const secondHistory = second.getByRole('region', { name: groupName, exact: true })
    await expect(secondHistory.getByText(text, { exact: true })).toBeInViewport()
    await expect(secondHistory.locator('.message-readers-button')).toHaveCount(0)
    await expect(readerNames).toHaveText([firstUsername, secondUsername])
    await expect(receipt).toHaveText('✓✓')

    await owner.setViewportSize({ width: 320, height: narrowViewport.height })
    await expect(readers).toBeVisible()
    await expect(readersButton).toHaveCSS('min-height', '44px')
    await expect.poll(() => owner.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    await readers.getByRole('button', { name: 'Закрыть', exact: true }).click()
    await expect(readers).toHaveCount(0)
    await expect(readersButton).toBeFocused()
    await owner.keyboard.press('Space')
    await expect(readerNames).toHaveText([firstUsername, secondUsername])

    const settings = owner.getByRole('region', { name: 'Настройки группы' })
    await settings.getByRole('button', { name: 'Показать участников', exact: true }).click()
    await settings.getByRole('button', { name: `Исключить ${firstUsername}`, exact: true }).click()
    await settings.getByRole('button', { name: 'Подтвердить исключение', exact: true }).click()
    await expect(readerNames).toHaveText([secondUsername])
    await expect(receipt).toHaveText('✓✓')
    await expect(first.getByRole('region', { name: 'Переписки', exact: true })).toBeVisible()
    await expect(firstRow).toHaveCount(0)

    await settings.getByRole('button', { name: `Исключить ${secondUsername}`, exact: true }).click()
    await settings.getByRole('button', { name: 'Подтвердить исключение', exact: true }).click()
    await expect(readers.getByRole('status')).toHaveText('Пока никто не прочитал.')
    await expect(receipt).toHaveText('✓')
    await expect(second.getByRole('region', { name: 'Переписки', exact: true })).toBeVisible()
    await expect(secondRow).toHaveCount(0)
    await expect(ownerHistory.getByLabel('Сообщение', { exact: true })).toHaveValue('Сохранённый черновик')

    await readersButton.focus()
    await owner.keyboard.press('Escape')
    await expect(readers).toHaveCount(0)
    await expect(readersButton).toHaveAttribute('aria-expanded', 'false')
    await ownerHistory.getByRole('button', { name: 'К списку переписок', exact: true }).click()
    await expect(ownerRow).toBeVisible()
    await expect(ownerRow.locator('.message-read-receipt')).toHaveCount(0)
  } finally {
    await Promise.all([firstContext.close(), secondContext.close()])
  }
})
