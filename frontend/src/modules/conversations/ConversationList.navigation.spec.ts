import { flushPromises } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import ConversationHistory from './ConversationHistory.vue'
import { setupListTests, mountList, aliceConversation, message } from './listTestSupport'
import { conversationListResponse } from '../../test/conversationListResponse'

setupListTests()

test('opens the selected conversation and shows the latest page in chronological order', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([aliceConversation]))
    .mockResolvedValueOnce(
      Response.json({
        messages: [message(12, 8, 'Второе сообщение'), message(11, 8, 'Первое сообщение')],
        next_cursor: 11,
      }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const conversation = wrapper.get('li button')
  await conversation.trigger('click')
  await flushPromises()

  expect(fetchMock).toHaveBeenNthCalledWith(
    2,
    expect.objectContaining({
      method: 'GET',
      url: `${window.location.origin}/api/conversations/8/messages`,
    }),
  )
  expect(conversation.attributes('aria-current')).toBe('true')
  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('h2').text()).toBe('Алиса')
  expect(history.findAll('.message-text').map((item) => item.text())).toEqual([
    'Первое сообщение',
    'Второе сообщение',
  ])
})

test('preserves the open draft when returning to the list and reopening the same conversation', async () => {
  vi.stubGlobal('matchMedia', () => Object.assign(new EventTarget(), { matches: true }))
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([aliceConversation]))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const conversation = wrapper.get('li button')
  await conversation.trigger('click')
  await flushPromises()

  expect(wrapper.classes()).toContain('is-history-visible')
  const history = wrapper.getComponent(ConversationHistory)
  expect(history.props('isVisible')).toBe(true)
  await history.get('textarea').setValue('Черновик')
  await wrapper.get('button.conversation-back').trigger('click')

  expect(wrapper.classes()).not.toContain('is-history-visible')
  expect(history.props('isVisible')).toBe(false)
  await conversation.trigger('click')

  expect(wrapper.classes()).toContain('is-history-visible')
  expect(history.props('isVisible')).toBe(true)
  expect(wrapper.getComponent(ConversationHistory).get('textarea').element.value).toBe('Черновик')
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

test('cancels the previous history request when another conversation is selected', async () => {
  let finishFirstRequest: ((response: Response) => void) | undefined
  const firstRequest = new Promise<Response>((resolve) => {
    finishFirstRequest = resolve
  })
  const borisConversation = { ...aliceConversation, id: 9, title: 'Борис' }
  const fetchMock = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(conversationListResponse([aliceConversation, borisConversation]))
    .mockReturnValueOnce(firstRequest)
    .mockResolvedValueOnce(
      Response.json({ messages: [message(13, 9, 'Сообщение от Бориса')], next_cursor: null }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  const [alice, boris] = wrapper.findAll('li button')
  await alice.trigger('click')
  expect(wrapper.getComponent(ConversationHistory).get('[role="status"]').text()).toBe(
    'Загружаем сообщения…',
  )
  await boris.trigger('click')
  await flushPromises()

  expect(fetchMock.mock.calls[1][0].signal.aborted).toBe(true)
  finishFirstRequest?.(
    Response.json({ messages: [message(10, 8, 'Сообщение от Алисы')], next_cursor: null }),
  )
  await flushPromises()

  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('h2').text()).toBe('Борис')
  expect(history.findAll('.message-text').map((item) => item.text())).toEqual(['Сообщение от Бориса'])
})

test('allows retrying a failed history request and shows an empty conversation', async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(conversationListResponse([aliceConversation]))
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)

  const wrapper = mountList()
  await flushPromises()
  await wrapper.get('li button').trigger('click')
  await flushPromises()

  const history = wrapper.getComponent(ConversationHistory)
  expect(history.get('[role="alert"]').text()).toBe('Не удалось загрузить сообщения.')
  const retry = history.findAll('button').find((button) => button.text() === 'Повторить')
  expect(retry).toBeDefined()
  await retry?.trigger('click')
  await flushPromises()

  expect(history.get('[role="status"]').text()).toBe('В этой переписке пока нет сообщений.')
})
