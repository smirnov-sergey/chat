import type { ConversationSummary } from './api'
import type { ConversationMessage } from './messagesApi'

type MessageDisplayOptions = {
  conversationType: ConversationSummary['type']
  currentUserId: number
  currentUsername: string
  firstNewId?: number
  firstUnreadId?: number
}

export function getMessagesForDisplay(messages: readonly ConversationMessage[], options: MessageDisplayOptions) {
  const { conversationType, currentUserId, currentUsername, firstNewId, firstUnreadId } = options
  const datedMessages = messages.map((message) => {
    const date = new Date(message.created_at)
    return { message, date, day: localDay(date) }
  })
  const isPersonal = conversationType === 'personal'
  let authorShown = false

  return datedMessages.map(({ message, date, day }, index) => {
    const previous = datedMessages[index - 1]
    const next = datedMessages[index + 1]
    const startsDay = previous?.day !== day
    const startsNewMessages = message.id === firstNewId
    const startsUnreadMessages = message.id === firstUnreadId
    const continuesSeries = !isPersonal && !startsDay && !startsNewMessages && !startsUnreadMessages &&
      belongsToSameSeries(message, previous?.message)
    const hasNextInSeries = !isPersonal && next?.day === day &&
      next.message.id !== firstNewId && next.message.id !== firstUnreadId &&
      belongsToSameSeries(message, next.message)
    if (!continuesSeries) {
      authorShown = false
    }
    const author = !isPersonal && message.kind === 'sent' && !authorShown
      ? message.sender_username || (message.sender_user_id === currentUserId ? currentUsername : undefined)
      : undefined
    authorShown ||= Boolean(author)

    return { message, date, day, startsDay, startsNewMessages, startsUnreadMessages, author, continuesSeries, hasNextInSeries }
  })
}

function localDay(date: Date) {
  const year = String(date.getFullYear()).padStart(4, '0')
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

function belongsToSameSeries(message: ConversationMessage, neighbor?: ConversationMessage) {
  return message.kind === 'sent' && neighbor?.kind === 'sent' &&
    neighbor.sender_user_id === message.sender_user_id
}
