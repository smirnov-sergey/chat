import { randomBytes } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { expect, test, type Locator } from '@playwright/test'
import type { ConversationMessage } from '../src/api/conversations'
import { registerUser, sendMessage } from './support/chat'
import { createConversationStreamProxy } from './support/conversation-stream-proxy'

const photo = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGPQSPMFAAGVANymAmfyAAAAAElFTkSuQmCC',
  'base64',
)
const filename = 'фото.png'

async function selectPhoto(conversation: Locator) {
  await conversation.locator('input[type="file"]').setInputFiles({ name: filename, mimeType: 'image/png', buffer: photo })
  await expect(conversation.locator('.message-file-name')).toHaveText(filename)
  await expect(conversation.locator('.message-file-preview')).toBeVisible()
}

async function expectLoadedImage(message: Locator, fileUrl: string) {
  const image = message.getByRole('img', { name: filename, exact: true })
  await expect(image).toBeVisible()
  await expect(image).toHaveAttribute('src', fileUrl)
  await expect.poll(() => image.evaluate((element: HTMLImageElement) => element.naturalWidth)).toBe(1)
}

async function editCaption(message: Locator, conversation: Locator, caption: string) {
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

test('shares images in a direct conversation and synchronizes caption edits and deletion', async ({ page: alice, browser, baseURL }) => {
  test.setTimeout(60_000)
  if (!baseURL) {
    throw new Error('The browser scenario requires a base URL')
  }
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const proxy = await createConversationStreamProxy(baseURL)
  const borisContext = await browser.newContext({ baseURL: proxy.url, viewport: { width: 1280, height: 800 } })
    .catch(async (error) => {
      await proxy.close()
      throw error
    })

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
    const caption = 'Фото с прогулки'
    const editedCaption = 'Фото с прогулки в парке'
    await sendMessage(aliceHistory, retained)
    await expect(borisHistory.getByText(retained, { exact: true })).toBeVisible()

    await selectPhoto(aliceHistory)
    await aliceHistory.getByRole('textbox', { name: 'Подпись (необязательно)', exact: true }).fill(caption)
    const [sent] = await Promise.all([
      alice.waitForResponse((response) => response.request().method() === 'POST' &&
        new URL(response.url()).pathname === `/api/conversations/${conversationId}/messages`),
      aliceHistory.getByRole('button', { name: 'Отправить', exact: true }).click(),
    ])
    expect(sent.status()).toBe(201)
    const message: ConversationMessage = await sent.json()
    expect(message.file?.filename).toBe(filename)
    const fileUrl = `/api/conversations/${conversationId}/messages/${message.id}/files/${message.file!.id}`
    const aliceMessage = aliceHistory.locator(`[data-message-id="${message.id}"]`)
    const borisMessage = borisHistory.locator(`[data-message-id="${message.id}"]`)
    await expectLoadedImage(aliceMessage, fileUrl)
    await expectLoadedImage(borisMessage, fileUrl)
    await expect(borisMessage.locator('.message-text')).toHaveText(caption)
    await expect(aliceHistory.locator('.message-file-selection')).toHaveCount(0)
    await expect(aliceHistory.getByRole('textbox', { name: 'Сообщение', exact: true })).toHaveValue('')
    await expect(aliceRow.locator('.conversation-preview')).toHaveText(`Фото: ${caption}`)
    await expect(borisRow.locator('.conversation-preview')).toHaveText(`Фото: ${caption}`)

    const [download] = await Promise.all([
      boris.waitForEvent('download'),
      borisMessage.getByRole('link', { name: `Скачать ${filename}`, exact: true }).click(),
    ])
    expect(download.suggestedFilename()).toBe(filename)
    expect(await download.failure()).toBeNull()
    expect(await readFile(await download.path())).toEqual(photo)

    await borisHistory.getByRole('button', { name: 'Поиск', exact: true }).click()
    const search = borisHistory.getByRole('region', { name: 'Поиск сообщений', exact: true })
    await search.getByLabel('Текст сообщения', { exact: true }).fill('прогулки')
    await search.getByRole('button', { name: 'Найти', exact: true }).click()
    const result = search.locator(`[data-search-result-id="${message.id}"]`)
    await expect(result.locator('.search-result-file')).toHaveText('Фото')
    await expect(result.locator('mark')).toHaveText('прогулки')
    await result.click()
    const selected = search.locator('.context-message-selected')
    await expectLoadedImage(selected, fileUrl)
    await editCaption(aliceMessage, aliceHistory, editedCaption)
    await expect(selected.locator('.context-message-text')).toHaveText(editedCaption)
    await expect(selected.locator('.message-edited-indicator')).toHaveText('изменено')
    await expectLoadedImage(selected, fileUrl)
    await search.getByRole('button', { name: 'К результатам', exact: true }).click()
    await expect(result.locator('.search-result-text')).toHaveText(editedCaption)
    await borisHistory.getByRole('button', { name: 'Закрыть поиск', exact: true }).click()
    await expect(borisMessage.locator('.message-text')).toHaveText(editedCaption)

    proxy.pause()
    await editCaption(aliceMessage, aliceHistory, '')
    await expect(borisRow.locator('.conversation-preview')).toHaveText('Фото')
    await expect(borisMessage.locator('.message-text')).toHaveText(editedCaption)
    const reconnected = boris.waitForResponse((response) => response.ok() &&
      new URL(response.url()).pathname === `/api/conversations/${conversationId}/events`)
    proxy.resume()
    await reconnected
    await expect(borisMessage.locator('.message-text')).toHaveCount(0)
    await expectLoadedImage(borisMessage, fileUrl)
    await expect(borisMessage.locator('.message-edited-indicator')).toHaveText('изменено')

    await boris.reload()
    await borisRow.click()
    await expectLoadedImage(borisMessage, fileUrl)
    await expect(borisMessage.locator('.message-text')).toHaveCount(0)

    await aliceMessage.getByRole('button', { name: 'Удалить сообщение', exact: true }).click()
    const dialog = aliceHistory.getByRole('dialog', { name: 'Удалить сообщение?' })
    await dialog.getByRole('radio', { name: 'У всех', exact: true }).check()
    await dialog.getByRole('button', { name: 'Удалить', exact: true }).click()
    await expect(aliceMessage).toHaveCount(0)
    await expect(borisMessage).toHaveCount(0)
    await expect(borisRow.locator('.conversation-preview')).toHaveText(retained)
    expect((await boris.request.get(fileUrl)).status()).toBe(404)
  } finally {
    await borisContext.close().finally(() => proxy.close())
  }
})

test('recovers and retries an image whose saved HTTP response was lost', async ({ page: alice, browser, baseURL }) => {
  test.setTimeout(60_000)
  const suffix = randomBytes(8).toString('hex')
  const borisUsername = `boris_${suffix}`
  const borisContext = await browser.newContext({ baseURL })

  try {
    const boris = await borisContext.newPage()
    await registerUser(alice, `alice_${suffix}`, 'Алиса')
    await registerUser(boris, borisUsername, 'Борис')
    const created = await alice.request.post('/api/conversations/direct', { data: { recipient_username: borisUsername } })
    expect(created.status()).toBe(200)
    const { id: conversationId }: { id: number } = await created.json()
    const messagesPath = `/api/conversations/${conversationId}/messages`

    // Keep recovery explicit while forwarding every upload to the real backend.
    await alice.route(`**/api/conversations/${conversationId}/events`, (route) => route.fulfill({ status: 204 }))
    const attempts: ConversationMessage[] = []
    let dropNextResponse = true
    await alice.route((url) => url.pathname === messagesPath, async (route) => {
      if (route.request().method() !== 'POST') {
        return route.fallback()
      }
      expect(route.request().headers()['content-type']).toMatch(/^multipart\/form-data; boundary=/)
      const response = await route.fetch()
      expect(response.status()).toBe(201)
      const message: ConversationMessage = await response.json()
      expect(message.client_message_id).toBeTruthy()
      expect(message.file?.filename).toBe(filename)
      expect(message.file?.size).toBe(photo.length)
      attempts.push(message)
      if (dropNextResponse) {
        dropNextResponse = false
        return route.abort('failed')
      }
      return route.fulfill({ response })
    })

    await alice.reload()
    await alice.getByRole('region', { name: 'Переписки', exact: true }).getByRole('button', { name: 'Борис', exact: true }).click()
    const conversation = alice.getByRole('region', { name: 'Борис', exact: true })
    const history = conversation.getByRole('region', { name: 'История сообщений', exact: true })
    const composer = conversation.getByRole('textbox', { name: 'Подпись (необязательно)', exact: true })
    const emptyComposer = conversation.getByRole('textbox', { name: 'Сообщение', exact: true })
    const send = conversation.getByRole('button', { name: 'Отправить', exact: true })
    const refresh = conversation.getByRole('button', { name: 'Обновить историю', exact: true })
    const sendError = conversation.getByRole('alert').filter({ hasText: 'Не удалось подтвердить отправку.' })
    const caption = 'Фото с потерянным ответом\nВторая строка'
    const wireCaption = caption.replace('\n', '\r\n')

    await selectPhoto(conversation)
    await composer.fill(caption)
    await send.click()
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(caption)
    await expect(conversation.locator('.message-file-name')).toHaveText(filename)
    expect(attempts).toHaveLength(1)
    const first = attempts[0]
    expect(first.text).toBe(wireCaption)

    await refresh.click()
    await expect(emptyComposer).toHaveValue('')
    await expect(conversation.locator('.message-file-selection')).toHaveCount(0)
    await expect(sendError).toHaveCount(0)
    expect(attempts).toHaveLength(2)
    expect(attempts[1]).toMatchObject(first)
    await expect(history.locator('.message-image')).toHaveCount(1)
    await expectLoadedImage(history.locator(`[data-message-id="${first.id}"]`), `${messagesPath}/${first.id}/files/${first.file!.id}`)

    // An intentional new send gets a new UUID, even with identical content.
    dropNextResponse = true
    await selectPhoto(conversation)
    await composer.fill(caption)
    await send.click()
    await expect(sendError).toBeVisible()
    await expect(composer).toHaveValue(caption)
    await expect(conversation.locator('.message-file-name')).toHaveText(filename)
    expect(attempts).toHaveLength(3)
    const second = attempts[2]
    expect(second.client_message_id).not.toBe(first.client_message_id)
    expect(second.id).not.toBe(first.id)
    expect(second.file!.id).not.toBe(first.file!.id)

    await send.click()
    await expect(emptyComposer).toHaveValue('')
    await expect(conversation.locator('.message-file-selection')).toHaveCount(0)
    await expect(sendError).toHaveCount(0)
    expect(attempts).toHaveLength(4)
    expect(attempts[3]).toMatchObject(second)
    await expect(history.locator('.message-image')).toHaveCount(2)
    await expectLoadedImage(history.locator(`[data-message-id="${second.id}"]`), `${messagesPath}/${second.id}/files/${second.file!.id}`)

    const response = await boris.request.get(messagesPath)
    expect(response.ok()).toBe(true)
    const page = await response.json()
    expect(page.next_cursor).toBeNull()
    expect(page.messages).toEqual([expect.objectContaining(second), expect.objectContaining(first)])
    for (const message of [first, second]) {
      const fileResponse = await boris.request.get(`${messagesPath}/${message.id}/files/${message.file!.id}`)
      expect(fileResponse.ok()).toBe(true)
      expect(await fileResponse.body()).toEqual(photo)
    }
  } finally {
    await borisContext.close()
  }
})
