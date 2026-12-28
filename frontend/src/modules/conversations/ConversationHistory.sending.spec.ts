import { flushPromises } from '@vue/test-utils'
import { expect, test } from 'vitest'
import { setupHistoryTests, draft, savedMessage, editedMessage, incomingForReading, stubFetch, historyProps, openHistory } from './historyTestSupport'

setupHistoryTests()

test('submits the draft only on an unmodified Enter outside IME composition', async () => {
  const fetchMock = stubFetch().mockImplementationOnce(async (request) => Response.json({
    ...savedMessage, client_message_id: (await request.clone().json()).client_message_id,
  }, { status: 201 }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)

  for (const options of [{ isComposing: true }, { shiftKey: true }, { repeat: true }]) {
    await field.trigger('keydown', { key: 'Enter', ...options })
  }
  expect(fetchMock).toHaveBeenCalledOnce()

  await field.trigger('keydown', { key: 'Enter' })
  await flushPromises()

  const request = fetchMock.mock.calls[1][0]
  expect(request.method).toBe('POST')
  expect(await request.json()).toEqual({ text: draft, client_message_id: expect.stringMatching(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/) })
  expect(field.element.value).toBe('')
})

test('shows the saved message and clears the draft after the server confirms the send', async () => {
  let confirmSend: (response: Response) => void = () => {
    throw new Error('Send response is not pending')
  }
  const pendingResponse = new Promise<Response>((resolve) => {
    confirmSend = resolve
  })
  const fetchMock = stubFetch().mockReturnValueOnce(pendingResponse)
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)

  await wrapper.get('form').trigger('submit')
  await wrapper.get('form').trigger('submit')

  expect(fetchMock).toHaveBeenCalledTimes(2)
  const request = fetchMock.mock.calls[1][0]
  expect(request.url).toBe(`${window.location.origin}/api/conversations/8/messages`)
  expect(request.method).toBe('POST')
  const body = await request.json()
  expect(body).toEqual({ text: draft, client_message_id: expect.any(String) })
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.find('li').exists()).toBe(false)

  confirmSend(Response.json({ ...savedMessage, client_message_id: body.client_message_id }, { status: 201 }))
  await flushPromises()

  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe('')
})

test.each([
  { edit: undefined, reuse: true },
  { edit: 'Новый черновик', reuse: false },
])('uses the appropriate client message ID when retrying, reuse=$reuse', async ({ edit, reuse }) => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const first = await fetchMock.mock.calls[1][0].json()
  if (edit !== undefined) await field.setValue(edit)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const retry = await fetchMock.mock.calls[2][0].json()
  expect(retry.text).toBe(edit ?? draft)
  expect(retry.client_message_id === first.client_message_id).toBe(reuse)
  expect(field.element.value).toBe('')
})

test('preserves the draft and starts a new send attempt only when requested after HTTP 410', async () => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ error: 'message deleted' }, { status: 410 }))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const first = await fetchMock.mock.calls[1][0].json()

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const retry = await fetchMock.mock.calls[2][0].json()
  expect(retry).toEqual(first)
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение уже было отправлено и удалено. Повторная отправка создаст новое сообщение.')
  expect(field.element.value).toBe(draft)
  expect(wrapper.find('.message-text').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('Обновить историю')

  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const next = await fetchMock.mock.calls[3][0].json()
  expect(next.text).toBe(draft)
  expect(next.client_message_id).not.toBe(first.client_message_id)
  expect(field.element.value).toBe('')
  expect(wrapper.get('.message-text').text()).toBe(draft.trim())
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test.each([
  { edit: undefined, expected: '' },
  { edit: 'Новый черновик', expected: 'Новый черновик' },
])('recovers the sent message and leaves $expected in the composer', async ({ edit, expected }) => {
  let clientMessageId: string | undefined
  const fetchMock = stubFetch()
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({
      messages: [{ ...savedMessage, client_message_id: clientMessageId }], next_cursor: null,
    }))
    .mockImplementationOnce(async () => Response.json({
      messages: [{ ...savedMessage, client_message_id: clientMessageId }], next_cursor: null,
    }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(fetchMock).toHaveBeenCalledTimes(2)

  if (edit !== undefined) {
    await wrapper.get('textarea').setValue(edit)
  }
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET', 'GET'])
  expect(wrapper.get('.message-text').element.textContent?.trim()).toBe(draft.trim())
  expect(wrapper.get('textarea').element.value).toBe(expected)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

function stubUnconfirmedEditedSend(text = editedMessage.text) {
  let clientMessageId: string
  const stored = () => ({ ...editedMessage, text, client_message_id: clientMessageId })
  const fetchMock = stubFetch()
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.clone().json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
  return { fetchMock, stored }
}

test.each([
  { text: editedMessage.text, newDraft: undefined, expected: '' },
  { text: editedMessage.text, newDraft: 'Новый черновик', expected: 'Новый черновик' },
  { text: draft, newDraft: undefined, expected: '' },
])('verifies an edited send with its original text and UUID, preserving draft $expected', async ({ text, newDraft, expected }) => {
  const { fetchMock, stored } = stubUnconfirmedEditedSend(text)
  let finishVerification!: (response: Response) => void
  fetchMock.mockReturnValueOnce(new Promise((resolve) => { finishVerification = resolve }))
  const wrapper = await openHistory()
  const field = wrapper.get('textarea')
  await field.setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  if (newDraft !== undefined) await field.setValue(newDraft)
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'POST', 'GET', 'GET', 'POST'])
  const original = await fetchMock.mock.calls[1][0].json()
  expect(await fetchMock.mock.calls[4][0].json()).toEqual(original)
  expect(original.text).toBe(draft)
  expect(field.element.value).toBe(newDraft ?? draft)
  expect(wrapper.get('form button[type="submit"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('.message-text').text()).toBe(text.trim())

  const current = { ...stored(), text: 'Следующая редакция', edited_at: '2026-12-15T10:06:00Z' }
  finishVerification(Response.json(current, { status: 201 }))
  await flushPromises()
  expect(wrapper.findAll('.message')).toHaveLength(1)
  expect(wrapper.get('.message-text').text()).toBe(current.text)
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
  expect(field.element.value).toBe(expected)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('retains the original attempt after a failed verification of an edited message', async () => {
  const { fetchMock, stored } = stubUnconfirmedEditedSend()
  fetchMock.mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json({ messages: [stored()], next_cursor: null }))
    .mockImplementationOnce(async () => Response.json(stored(), { status: 201 }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
  expect(wrapper.get('textarea').element.value).toBe(draft)

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  const requests = fetchMock.mock.calls.map(([request]) => request).filter((request) => request.method === 'POST')
  const bodies = await Promise.all(requests.map((request) => request.json()))
  expect(bodies).toHaveLength(3)
  expect(bodies[1]).toEqual(bodies[0])
  expect(bodies[2]).toEqual(bodies[0])
  expect(wrapper.get('textarea').element.value).toBe('')
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test.each([
  { status: 409, error: 'Идентификатор отправки уже использован для другого сообщения.' },
  { status: 410, error: 'Сообщение уже было отправлено и удалено.' },
])('keeps the draft when the server rejects verification of an edited message with HTTP $status', async ({ status, error }) => {
  const { fetchMock } = stubUnconfirmedEditedSend()
  fetchMock.mockResolvedValueOnce(new Response(null, { status }))
    .mockImplementationOnce(async (request) => {
      const body = await request.clone().json()
      return Response.json({ ...savedMessage, id: 13, text: body.text, client_message_id: body.client_message_id }, { status: 201 })
    })
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain(error)
  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(fetchMock).toHaveBeenCalledTimes(5)
  expect(wrapper.find('[data-message-id="12"]').exists()).toBe(status === 409)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const original = await fetchMock.mock.calls[1][0].json()
  const next = await fetchMock.mock.calls[5][0].json()
  expect(next.text).toBe(draft)
  expect(next.client_message_id).not.toBe(original.client_message_id)
  expect(wrapper.get('textarea').element.value).toBe('')
})

test('accepts an edited message returned by a manual retry of the original send', async () => {
  const fetchMock = stubFetch()
    .mockRejectedValueOnce(new TypeError('Network request failed'))
    .mockImplementationOnce(async (request) => Response.json({
      ...editedMessage, client_message_id: (await request.clone().json()).client_message_id,
    }, { status: 201 }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(await fetchMock.mock.calls[2][0].json()).toEqual(await fetchMock.mock.calls[1][0].json())
  expect(wrapper.get('textarea').element.value).toBe('')
  expect(wrapper.get('.message-text').text()).toBe(editedMessage.text.trim())
  expect(wrapper.get('.message-edited-indicator').text()).toBe('изменено')
})

test.each([
  { scenario: 'legacy message without client ID', message: { ...savedMessage }, matchingClientID: false },
  { scenario: 'outgoing message with another client ID', message: { ...savedMessage, client_message_id: '98b70985-cc56-4df5-b39f-b951a9976712' }, matchingClientID: false },
  { scenario: 'incoming message with the same client ID', message: incomingForReading, matchingClientID: true },
  { scenario: 'outgoing message with the same client ID and different text', message: { ...savedMessage, text: 'Другой текст' }, matchingClientID: true },
  { scenario: 'message from another conversation with the same client ID', message: { ...savedMessage, conversation_id: 9 }, matchingClientID: true },
])('keeps the draft when history contains $scenario', async ({ message, matchingClientID }) => {
  let clientMessageId: string | undefined
  stubFetch([savedMessage])
    .mockImplementationOnce(async (request) => {
      clientMessageId = (await request.json()).client_message_id
      throw new TypeError('Network request failed')
    })
    .mockImplementationOnce(async () => Response.json({
      messages: [{
        ...message, id: savedMessage.id + 1,
        ...(matchingClientID ? { client_message_id: clientMessageId } : {}),
      }],
      next_cursor: null,
    }))
    .mockImplementationOnce(async () => Response.json({
      messages: [savedMessage, ...(message.conversation_id === historyProps.conversationId ? [{
        ...message, id: savedMessage.id + 1,
        ...(matchingClientID ? { client_message_id: clientMessageId } : {}),
      }] : [])],
      next_cursor: null,
    }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  await wrapper.get('.refresh-history-button').trigger('click')
  await flushPromises()

  expect(wrapper.get('textarea').element.value).toBe(draft)
  expect(wrapper.get('[role="alert"]').text()).toContain('Не удалось подтвердить отправку')
})

test.each([
  { status: 400, message: 'Введите от 1 до 4000 символов. Сообщение должно содержать текст.' },
  { status: 404, message: 'Переписка недоступна.' },
  { status: 409, message: 'Идентификатор отправки уже использован для другого сообщения. Повторите отправку.' },
  { status: 410, message: 'Сообщение уже было отправлено и удалено. Повторная отправка создаст новое сообщение.' },
])('keeps the draft and displays an error on HTTP $status', async ({ status, message }) => {
  stubFetch().mockResolvedValueOnce(new Response(null, { status }))
  const wrapper = await openHistory()
  await wrapper.get('textarea').setValue(draft)
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(wrapper.get('[role="alert"]').text()).toBe(message)
  expect(wrapper.get('textarea').element.value).toBe(draft)
})
