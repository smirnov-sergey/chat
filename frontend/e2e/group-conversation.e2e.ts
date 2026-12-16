import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { narrowViewport, registerUser, sendMessage } from './support/chat'

test('group members exchange messages after the invitation is accepted', async ({
  page: owner,
  browser,
  baseURL,
}) => {
  const suffix = randomBytes(8).toString('hex')
  const inviteeUsername = `boris_${suffix}`
  const groupName = 'Команда'
  const ownerMessage = 'Добро пожаловать в группу!'
  const inviteeMessage = 'Спасибо за приглашение!'
  const inviteeContext = await browser.newContext({ baseURL, viewport: narrowViewport })

  try {
    const invitee = await inviteeContext.newPage()
    await registerUser(owner, `alice_${suffix}`, 'Алиса')
    await registerUser(invitee, inviteeUsername, 'Борис')

    await owner.getByText('Новая группа', { exact: true }).click()
    const groupForm = owner.getByRole('form', { name: 'Новая группа', exact: true })
    await groupForm.getByLabel('Название группы').fill(groupName)
    await groupForm.getByLabel('Имена пользователей для приглашения').fill(inviteeUsername)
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
    await expect(inviteeHistory.getByText(ownerMessage, { exact: true })).toBeVisible()
    await expect(inviteeList).toBeHidden()
    await sendMessage(inviteeHistory, inviteeMessage)

    await owner.reload()
    await owner
      .getByRole('region', { name: 'Переписки', exact: true })
      .getByRole('button', { name: groupName, exact: true })
      .click()
    await expect(ownerHistory.getByText(inviteeMessage, { exact: true })).toBeVisible()
  } finally {
    await inviteeContext.close()
  }
})
