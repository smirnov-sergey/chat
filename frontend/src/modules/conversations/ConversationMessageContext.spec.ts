import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import ConversationMessageContext from './ConversationMessageContext.vue'
import type { ConversationMessage } from './messagesApi'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())
afterEach(() => vi.restoreAllMocks())

const message = {
  id: 12, conversation_id: 8, sender_user_id: 2, sender_username: 'boris', kind: 'sent',
  text: 'Найденное сообщение', created_at: '2026-12-15T10:00:00Z',
} satisfies ConversationMessage

function openContext() {
  return mount(ConversationMessageContext, { props: { conversationId: 8, messageId: 12 } })
}

test('focuses and positions the selected message among ordinary and system records', async () => {
  const earlier = { ...message, id: 11, kind: 'joined_by_link', text: 'Вступление в группу' }
  const later = { ...message, id: 13, text: 'Следующее' }
  const edited = { ...message, edited_at: '2026-12-15T10:05:00Z' }
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [earlier], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [edited, later], next_cursor: null })))
  const focus = vi.spyOn(HTMLElement.prototype, 'focus')
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100)
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(40)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    return new DOMRect(0, this.dataset.contextMessageId === '12' ? 200 : 50, 100, 40)
  })
  const wrapper = openContext()
  await flushPromises()
  const rows = wrapper.findAll('.message-context-list li')

  expect(rows.map((row) => row.attributes('data-context-message-id'))).toEqual(['11', '12', '13'])
  expect(rows[0].classes()).toContain('context-message-system')
  expect(rows[0].find('time').exists()).toBe(false)
  expect(rows[1].classes()).toContain('context-message-selected')
  expect(rows[1].get('time').attributes('datetime')).toBe(message.created_at)
  expect(rows[1].get('.message-timestamp .message-edited-indicator').text()).toBe('изменено')
  expect(rows[0].find('.message-edited-indicator').exists()).toBe(false)
  expect(rows[2].find('.message-edited-indicator').exists()).toBe(false)
  expect(focus).toHaveBeenCalledWith({ preventScroll: true })
  expect(wrapper.get('.message-context-body').element.scrollTop).toBe(120)
})

test.each([
  { selector: '.message-image', file: { id: 21, filename: 'photo.png', size: 128, mime_type: 'image/png', metadata: { image_width: 256, image_height: 128 } } },
  { selector: '.message-document', file: { id: 21, filename: 'report.pdf', size: 128, mime_type: 'application/pdf', metadata: {} } },
  { selector: '.message-document', file: { id: 21, filename: 'report.docx', size: 128, mime_type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', metadata: {} } },
])('renders $file.filename with and without captions and retains the file when the caption is cleared', async ({ selector, file }) => {
  const earlier = { ...message, id: 11, text: 'Предыдущее' }
  const selected = { ...message, file }
  const later = { ...message, id: 13, text: '', file: { ...file, id: 22 } }
  const cleared = { ...selected, text: '', edited_at: '2026-12-15T10:05:00Z' }
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [earlier], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [selected, later], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [earlier, cleared, later], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [earlier, later], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()

  expect(wrapper.get('[data-context-message-id="11"]').find(selector).exists()).toBe(false)
  const selectedRow = wrapper.get('.context-message-selected')
  const fileElement = selectedRow.get(selector).element
  if (file.mime_type === 'image/png') {
    expect(selectedRow.get('img').attributes('src')).toBe('/api/conversations/8/messages/12/files/21')
  } else {
    expect(selectedRow.get('.message-document-name').text()).toBe(file.filename)
    expect(selectedRow.find('img').exists()).toBe(false)
  }
  expect(selectedRow.get(`${selector}-download`).attributes('href')).toBe('/api/conversations/8/messages/12/files/21')
  expect(selectedRow.get(`${selector}-download`).attributes('download')).toBe(file.filename)
  expect(selectedRow.get('.context-message-text').text()).toBe(selected.text)
  const laterRow = wrapper.get('[data-context-message-id="13"]')
  expect(laterRow.get(`${selector}-download`).attributes('href')).toBe('/api/conversations/8/messages/13/files/22')
  expect(laterRow.find('.context-message-text').exists()).toBe(false)

  await wrapper.setProps({ editingRevision: 1 })
  await flushPromises()
  expect(wrapper.get(`.context-message-selected ${selector}`).element).toBe(fileElement)
  expect(wrapper.get('.context-message-selected').find('.context-message-text').exists()).toBe(false)
  expect(wrapper.get('.context-message-selected .message-edited-indicator').text()).toBe('изменено')
  expect(wrapper.get('.context-message-selected time').attributes('datetime')).toBe(message.created_at)

  await wrapper.setProps({ deletionRevision: 1 })
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение недоступно.')
  expect(wrapper.find('.message-context-list').exists()).toBe(false)
  expect(wrapper.emitted('message-unavailable')).toEqual([[12]])
})

test('allows retrying after a context request fails', async () => {
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось загрузить историю вокруг сообщения.')

  await wrapper.get('.message-context-retry').trigger('click')
  await flushPromises()
  expect(wrapper.get('.context-message-selected p').text()).toBe(message.text)
  expect(fetchMock).toHaveBeenCalledTimes(4)
})

test('shows an unavailable message error when the anchor is absent', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [{ ...message, id: 13 }], next_cursor: null })))
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение недоступно.')
  expect(wrapper.find('.message-context-list').exists()).toBe(false)
})

test('propagates session expiration while loading context', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null })))
  const wrapper = openContext()
  await flushPromises()
  expect(wrapper.emitted('session-expired')).toEqual([[]])
})

test('removes deleted neighbours and reports when the selected message is deleted', async () => {
  const older = { ...message, id: 11 }
  const newer = { ...message, id: 13 }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [newer], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  await wrapper.setProps({ deletionRevision: 1 })
  await flushPromises()
  expect(wrapper.findAll('[data-context-message-id]').map((item) => item.attributes('data-context-message-id'))).toEqual(['12', '13'])
  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=10')
  await wrapper.setProps({ deletionRevision: 2 })
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Сообщение недоступно.')
  expect(wrapper.emitted('message-unavailable')).toEqual([[12]])
})

test('refreshes edited context messages by ID and preserves selection, focus and scroll', async () => {
  const older = { ...message, id: 11, text: 'Предыдущее' }
  const newer = { ...message, id: 13, text: 'Следующее' }
  const edited = { ...message, text: 'Изменённый текст', edited_at: '2026-12-15T10:05:00Z' }
  const editedOlder = { ...older, text: 'Изменённое предыдущее', edited_at: edited.edited_at }
  const unrelated = { ...message, id: 14 }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [older], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message, newer], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [editedOlder, edited, unrelated], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(ConversationMessageContext, {
    attachTo: document.body,
    props: { conversationId: 8, messageId: 12 },
  })
  await flushPromises()
  const selected = wrapper.get('.context-message-selected').element
  const body = wrapper.get('.message-context-body').element
  body.scrollTop = 100
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.dataset.contextMessageId === '11') {
      return new DOMRect(0, -100, 100, 50)
    }
    if (this === selected) {
      const offset = this.querySelector('.message-edited-indicator') ? 40 : 0
      return new DOMRect(0, 120 + offset - body.scrollTop, 100, 50)
    }
    return new DOMRect(0, 0, 100, 100)
  })
  expect(document.activeElement).toBe(selected)
  // Both revisions can change together when reconnecting.
  await wrapper.setProps({ deletionRevision: 1, editingRevision: 1 })
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(3)
  expect(new URL(fetchMock.mock.calls[2][0].url).search).toBe('?after_id=10')
  expect(wrapper.findAll('[data-context-message-id]').map((item) => item.attributes('data-context-message-id'))).toEqual(['11', '12'])
  expect(wrapper.get('[data-context-message-id="11"] p').text()).toBe(editedOlder.text)
  expect(wrapper.get('.context-message-selected p').text()).toBe(edited.text)
  expect(wrapper.get('.context-message-selected time').attributes('datetime')).toBe(message.created_at)
  expect(wrapper.findAll('.message-edited-indicator')).toHaveLength(2)
  expect(wrapper.get('.context-message-selected').element).toBe(selected)
  expect(document.activeElement).toBe(selected)
  expect(body.scrollTop).toBe(140)
  expect(wrapper.emitted('message-unavailable')).toBeUndefined()
})

test('queues editing revisions during loading and an in-flight reconciliation', async () => {
  const edited = { ...message, text: 'Первая редакция', edited_at: '2026-12-15T10:05:00Z' }
  const latest = { ...edited, text: 'Вторая редакция', edited_at: '2026-12-15T10:06:00Z' }
  let finishLoad!: (response: Response) => void
  let finishReconciliation!: (response: Response) => void
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockReturnValueOnce(new Promise((resolve) => { finishLoad = resolve }))
    .mockReturnValueOnce(new Promise((resolve) => { finishReconciliation = resolve }))
    .mockResolvedValueOnce(Response.json({ messages: [latest], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await wrapper.setProps({ editingRevision: 1 })
  expect(fetchMock).toHaveBeenCalledTimes(2)
  finishLoad(Response.json({ messages: [message], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(3)
  await wrapper.setProps({ editingRevision: 2 })
  await wrapper.setProps({ editingRevision: 3 })
  expect(fetchMock).toHaveBeenCalledTimes(3)
  finishReconciliation(Response.json({ messages: [edited], next_cursor: null }))
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(4)
  expect(wrapper.get('.context-message-selected p').text()).toBe(latest.text)
})

test('retains the context after a failed edit reconciliation and allows retrying', async () => {
  const edited = { ...message, text: 'Изменённый текст', edited_at: '2026-12-15T10:05:00Z' }
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(Response.json({ messages: [edited], next_cursor: null }))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  await wrapper.setProps({ editingRevision: 1 })
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toBe('Не удалось обновить фрагмент истории.')
  expect(wrapper.get('.context-message-selected p').text()).toBe(message.text)
  await wrapper.get('.message-context-body button').trigger('click')
  await flushPromises()
  expect(fetchMock).toHaveBeenCalledTimes(4)
  expect(wrapper.get('.context-message-selected p').text()).toBe(edited.text)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

test('aborts edit reconciliation when the context is closed', async () => {
  const fetchMock = vi.fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json({ messages: [], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ messages: [message], next_cursor: null }))
    .mockReturnValueOnce(new Promise(() => {}))
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = openContext()
  await flushPromises()
  await wrapper.setProps({ editingRevision: 1 })
  const request = fetchMock.mock.calls[2][0]
  expect(request.signal.aborted).toBe(false)
  wrapper.unmount()
  expect(request.signal.aborted).toBe(true)
})
