import { randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { expect, test, type Locator, type Page } from '@playwright/test'
import type { ConversationMessage } from '../src/modules/conversations/messagesApi'
import { editCaption, registerUser, sendMessage } from './support/chat'

type DocumentFixture = {
  filename: string
  mimeType: string
  label: string
  buffer: Buffer
}

function createPDF(): Buffer {
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] /Resources << >> >>',
  ]
  let content = '%PDF-1.4\n'
  const offsets = objects.map((object, index) => {
    const offset = content.length
    content += `${index + 1} 0 obj\n${object}\nendobj\n`
    return offset
  })
  const xrefOffset = content.length
  content += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`
  for (const offset of offsets) {
    content += `${String(offset).padStart(10, '0')} 00000 n \n`
  }
  content += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xrefOffset}\n%%EOF\n`
  return Buffer.from(content, 'ascii')
}

const documents: DocumentFixture[] = [
  { filename: 'Отчёт за месяц.pdf', mimeType: 'application/pdf', label: 'PDF', buffer: createPDF() },
  { filename: 'Договор.docx', mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    label: 'DOCX', buffer: readFileSync(new URL('./fixtures/message.docx', import.meta.url)) },
]

async function selectDocument(conversation: Locator, fixture: DocumentFixture, name = fixture.filename) {
  await conversation.locator('input[type="file"]').setInputFiles({ name, mimeType: fixture.mimeType, buffer: fixture.buffer })
  await expect(conversation.locator('.message-file-name')).toHaveText(name)
  await expect(conversation.locator('.message-file-size')).toHaveText(`${fixture.buffer.length} Б`)
  await expect(conversation.locator('.message-file-preview')).toHaveCount(0)
}

async function sendDocument(page: Page, conversation: Locator, conversationId: number, fixture: DocumentFixture, caption = ''): Promise<ConversationMessage> {
  await selectDocument(conversation, fixture)
  await conversation.getByRole('textbox', { name: 'Подпись (необязательно)', exact: true }).fill(caption)
  const [response] = await Promise.all([
    page.waitForResponse((response) => response.request().method() === 'POST' &&
      new URL(response.url()).pathname === `/api/conversations/${conversationId}/messages`),
    conversation.getByRole('button', { name: 'Отправить', exact: true }).click(),
  ])
  expect(response.status()).toBe(201)
  const message: ConversationMessage = await response.json()
  expect(message.file).toMatchObject({ filename: fixture.filename, mime_type: fixture.mimeType, size: fixture.buffer.length, metadata: {} })
  expect(message.text).toBe(caption)
  return message
}

function downloadUrl(message: ConversationMessage): string {
  return `/api/conversations/${message.conversation_id}/messages/${message.id}/files/${message.file!.id}`
}

async function expectDocument(message: Locator, saved: ConversationMessage, fixture: DocumentFixture, name = fixture.filename) {
  await expect(message.locator('.message-document-name')).toHaveText(name)
  await expect(message.locator('.message-document-details')).toHaveText(`${fixture.label} · ${fixture.buffer.length} Б`)
  await expect(message.locator('img')).toHaveCount(0)
  const download = message.getByRole('link', { name: `Скачать ${name}`, exact: true })
  await expect(download).toHaveAttribute('href', downloadUrl(saved))
  await expect(download).toHaveAttribute('download', name)
}

for (const fixture of documents) {
  const { filename, label, buffer } = fixture

  test(`shares a ${label} in a direct conversation, downloads it and synchronizes caption edits and deletion`, async ({ page: alice, browser, baseURL }) => {
    test.setTimeout(60_000)
    const suffix = randomBytes(8).toString('hex')
    const borisUsername = `boris_${suffix}`
    const borisContext = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } })
    try {
      const boris = await borisContext.newPage()
      await registerUser(alice, `alice_${suffix}`, 'Алиса')
      await registerUser(boris, borisUsername, 'Борис')
      const created = await alice.request.post('/api/conversations/direct', { data: { recipient_username: borisUsername } })
      expect(created.status()).toBe(200)
      const { id: conversationId }: { id: number } = await created.json()
      await Promise.all([alice.reload(), boris.reload()])
      const aliceRow = alice.getByRole('region', { name: 'Переписки', exact: true }).getByRole('button', { name: 'Борис', exact: true })
      const borisRow = boris.getByRole('region', { name: 'Переписки', exact: true }).getByRole('button', { name: 'Алиса', exact: true })
      await aliceRow.click()
      await borisRow.click()
      const aliceHistory = alice.getByRole('region', { name: 'Борис', exact: true })
      const borisHistory = boris.getByRole('region', { name: 'Алиса', exact: true })
      const retained = 'Предыдущее сообщение'
      const caption = 'Готовый договор'
      const editedCaption = 'Проверенный договор'
      await sendMessage(aliceHistory, retained)
      await expect(borisHistory.getByText(retained, { exact: true })).toBeVisible()

      const message = await sendDocument(alice, aliceHistory, conversationId, fixture, caption)
      const aliceMessage = aliceHistory.locator(`[data-message-id="${message.id}"]`)
      const borisMessage = borisHistory.locator(`[data-message-id="${message.id}"]`)
      await expectDocument(aliceMessage, message, fixture)
      await expectDocument(borisMessage, message, fixture)
      await expect(borisMessage.locator('.message-text')).toHaveText(caption)
      await expect(aliceHistory.locator('.message-file-selection')).toHaveCount(0)
      await expect(aliceRow.locator('.conversation-preview')).toHaveText(`${label}: ${caption}`)
      await expect(borisRow.locator('.conversation-preview')).toHaveText(`${label}: ${caption}`)

      const [download] = await Promise.all([
        boris.waitForEvent('download'),
        borisMessage.getByRole('link', { name: `Скачать ${filename}`, exact: true }).click(),
      ])
      expect(download.suggestedFilename()).toBe(filename)
      expect(await download.failure()).toBeNull()
      expect(await readFile(await download.path())).toEqual(buffer)

      await borisHistory.getByRole('button', { name: 'Поиск', exact: true }).click()
      const search = borisHistory.getByRole('region', { name: 'Поиск сообщений', exact: true })
      await search.getByLabel('Текст сообщения', { exact: true }).fill('договор')
      await search.getByRole('button', { name: 'Найти', exact: true }).click()
      const result = search.locator(`[data-search-result-id="${message.id}"]`)
      await expect(result.locator('.search-result-file')).toHaveText(`${label} · ${filename}`)
      await expect(result.locator('mark')).toHaveText('договор')
      await result.click()
      const selected = search.locator('.context-message-selected')
      await expectDocument(selected, message, fixture)

      await editCaption(aliceMessage, aliceHistory, editedCaption)
      await expect(selected.locator('.context-message-text')).toHaveText(editedCaption)
      await expect(selected.locator('.message-edited-indicator')).toHaveText('изменено')
      await expectDocument(selected, message, fixture)
      await search.getByRole('button', { name: 'К результатам', exact: true }).click()
      await expect(result.locator('.search-result-text')).toHaveText(editedCaption)
      await borisHistory.getByRole('button', { name: 'Закрыть поиск', exact: true }).click()
      await editCaption(aliceMessage, aliceHistory, '')
      await expect(borisRow.locator('.conversation-preview')).toHaveText(`${label}: ${filename}`)
      await expect(borisMessage.locator('.message-text')).toHaveCount(0)

      await boris.reload()
      await borisRow.click()
      await expectDocument(borisMessage, message, fixture)
      await expect(borisMessage.locator('.message-edited-indicator')).toHaveText('изменено')
      await expect(borisMessage.locator('.message-text')).toHaveCount(0)

      await aliceMessage.getByRole('button', { name: 'Удалить сообщение', exact: true }).click()
      const dialog = aliceHistory.getByRole('dialog', { name: 'Удалить сообщение?' })
      await dialog.getByRole('radio', { name: 'У всех', exact: true }).check()
      await dialog.getByRole('button', { name: 'Удалить', exact: true }).click()
      await expect(aliceMessage).toHaveCount(0)
      await expect(borisMessage).toHaveCount(0)
      await expect(borisRow.locator('.conversation-preview')).toHaveText(retained)
      expect((await boris.request.get(downloadUrl(message))).status()).toBe(404)
    } finally {
      await borisContext.close()
    }
  })

  test(`shares a ${label} without caption in a group and preserves the file for another member after deletion for self`, async ({ page: owner, browser, baseURL }) => {
    test.setTimeout(60_000)
    const suffix = randomBytes(8).toString('hex')
    const memberUsername = `boris_${suffix}`
    const groupName = 'Обмен документами'
    const memberContext = await browser.newContext({ baseURL, viewport: { width: 1280, height: 800 } })
    try {
      const member = await memberContext.newPage()
      await registerUser(owner, `alice_${suffix}`, 'Алиса')
      await registerUser(member, memberUsername, 'Борис')
      const created = await owner.request.post('/api/conversations/group', { data: { name: groupName, usernames: [memberUsername] } })
      expect(created.status()).toBe(201)
      const { id: conversationId }: { id: number } = await created.json()
      const accepted = await member.request.patch(`/api/conversations/invitations/${conversationId}`, { data: { status: 'accepted' } })
      expect(accepted.status()).toBe(204)
      await Promise.all([owner.reload(), member.reload()])
      const ownerRow = owner.getByRole('region', { name: 'Переписки', exact: true }).getByRole('button', { name: groupName, exact: true })
      const memberRow = member.getByRole('region', { name: 'Переписки', exact: true }).getByRole('button', { name: groupName, exact: true })
      await ownerRow.click()
      await memberRow.click()
      const ownerHistory = owner.getByRole('region', { name: groupName, exact: true })
      const memberHistory = member.getByRole('region', { name: groupName, exact: true })

      const message = await sendDocument(owner, ownerHistory, conversationId, fixture)
      const ownerMessage = ownerHistory.locator(`[data-message-id="${message.id}"]`)
      const memberMessage = memberHistory.locator(`[data-message-id="${message.id}"]`)
      await expectDocument(ownerMessage, message, fixture)
      await expectDocument(memberMessage, message, fixture)
      await expect(memberMessage.locator('.message-text')).toHaveCount(0)
      await expect(memberRow.locator('.conversation-preview')).toHaveText(`${label}: ${filename}`)
      await expect(memberMessage.getByRole('button', { name: 'Редактировать сообщение', exact: true })).toHaveCount(0)

      await ownerMessage.getByRole('button', { name: 'Удалить сообщение', exact: true }).click()
      const dialog = ownerHistory.getByRole('dialog', { name: 'Удалить сообщение?' })
      await dialog.getByRole('radio', { name: 'У себя', exact: true }).check()
      await dialog.getByRole('button', { name: 'Удалить', exact: true }).click()
      await expect(ownerMessage).toHaveCount(0)
      expect((await owner.request.get(downloadUrl(message))).status()).toBe(404)
      await expectDocument(memberMessage, message, fixture)
      const response = await member.request.get(downloadUrl(message))
      expect(response.ok()).toBe(true)
      expect(await response.body()).toEqual(buffer)
    } finally {
      await memberContext.close()
    }
  })

  test(`recovers a ${label} after a lost response in favorites on a 320 px screen`, async ({ page }) => {
    test.setTimeout(60_000)
    await page.setViewportSize({ width: 320, height: 800 })
    await registerUser(page, `saved_${randomBytes(8).toString('hex')}`, 'Алиса')
    const created = await page.request.post('/api/conversations/personal')
    expect(created.status()).toBe(200)
    const { id: conversationId }: { id: number } = await created.json()
    const messagesPath = `/api/conversations/${conversationId}/messages`
    await page.route(`**/api/conversations/${conversationId}/events`, (route) => route.fulfill({ status: 204 }))
    const attempts: ConversationMessage[] = []
    await page.route((url) => url.pathname === messagesPath, async (route) => {
      if (route.request().method() !== 'POST') {
        return route.fallback()
      }
      const response = await route.fetch()
      expect(response.status()).toBe(201)
      attempts.push(await response.json())
      return attempts.length === 1 ? route.abort('failed') : route.fulfill({ response })
    })

    await page.reload()
    await page.getByRole('button', { name: 'Избранное', exact: true }).click()
    const conversation = page.getByRole('region', { name: 'Избранное', exact: true })
    const extension = filename.slice(filename.lastIndexOf('.'))
    const longFilename = `отчёт-${'документ-'.repeat(12)}${extension}`
    await selectDocument(conversation, fixture, longFilename)
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    const caption = 'Личный отчёт'
    const composer = conversation.getByRole('textbox', { name: 'Подпись (необязательно)', exact: true })
    await composer.fill(caption)
    const send = conversation.getByRole('button', { name: 'Отправить', exact: true })
    await send.click()
    const sendError = conversation.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(caption)
    await expect(conversation.locator('.message-file-name')).toHaveText(longFilename)
    expect(attempts).toHaveLength(1)
    const first = attempts[0]
    expect(first.client_message_id).toBeTruthy()
    expect(first.file).toMatchObject({ filename: longFilename, mime_type: fixture.mimeType, size: buffer.length, metadata: {} })

    await conversation.getByRole('button', { name: 'Обновить историю', exact: true }).click()
    await expect(conversation.locator('.message-file-selection')).toHaveCount(0)
    await expect(sendError).toHaveCount(0)
    expect(attempts).toHaveLength(2)
    expect(attempts[1]).toMatchObject(first)
    const history = conversation.getByRole('region', { name: 'История сообщений', exact: true })
    await expect(history.locator('.message-document')).toHaveCount(1)
    const saved = history.locator(`[data-message-id="${first.id}"]`)
    await expectDocument(saved, first, fixture, longFilename)
    await expect(saved.locator('.message-text')).toHaveText(caption)
    await expect.poll(() => saved.locator('.message-document').evaluate((element) => {
      const history = element.closest<HTMLElement>('.history-body')!
      return element.getBoundingClientRect().width <= history.clientWidth && history.scrollWidth <= history.clientWidth
    })).toBe(true)
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    const response = await page.request.get(downloadUrl(first))
    expect(response.ok()).toBe(true)
    expect(await response.body()).toEqual(buffer)

    await saved.getByRole('button', { name: 'Удалить сообщение', exact: true }).click()
    const dialog = conversation.getByRole('dialog', { name: 'Удалить сообщение?' })
    await expect(dialog.getByRole('radio')).toHaveCount(0)
    await dialog.getByRole('button', { name: 'Удалить', exact: true }).click()
    await expect(saved).toHaveCount(0)
    expect((await page.request.get(downloadUrl(first))).status()).toBe(404)
  })
}
