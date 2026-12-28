import { computed, readonly, ref, shallowRef } from 'vue'
import { sendConversationMessage, type ConversationMessage } from './messagesApi'

type SendAttempt = { text: string; file: File | null; clientMessageId: string }
type SendError = 'invalid-message' | 'invalid-file' | 'too-large' | 'unavailable' | 'conflict' | 'deleted' | 'unconfirmed'

type MessageSendOptions = {
  conversationId: number
  currentUserId: number
  signal: AbortSignal
  canSend: () => boolean
  refreshMessages: () => Promise<readonly ConversationMessage[] | undefined>
  getRevision: () => number
  applySentMessage: (message: ConversationMessage, revision: number, recovered: boolean) => boolean | Promise<boolean>
  reconcileHistory: () => void
  removeDeletedMessage: (messageId: number) => Promise<void>
  onSessionExpired: () => void
}

export function useMessageSend(options: MessageSendOptions, sendMessage = sendConversationMessage) {
  const draft = ref('')
  const selectedFile = shallowRef<File | null>(null)
  const hasDraft = computed(() => draft.value !== '' || selectedFile.value !== null)
  const isSending = ref(false)
  const sendError = ref<SendError | null>(null)
  const sendRecovered = ref(false)
  let unconfirmedSend: SendAttempt | null = null

  async function send() {
    if (options.signal.aborted || !options.canSend() || !hasDraft.value || isSending.value) {
      return
    }

    const attempt = unconfirmedSend?.text === draft.value && unconfirmedSend.file === selectedFile.value
      ? unconfirmedSend
      : { text: draft.value, file: selectedFile.value, clientMessageId: crypto.randomUUID() }
    await submitMessage(attempt)
  }

  async function refreshHistory() {
    if (options.signal.aborted || isSending.value) {
      return
    }
    const attempt = unconfirmedSend
    const messages = await options.refreshMessages()
    if (options.signal.aborted || !messages || !attempt || attempt !== unconfirmedSend) {
      return
    }

    const message = messages.find((message) => message.kind === 'sent' &&
      message.conversation_id === options.conversationId && message.sender_user_id === options.currentUserId &&
      message.client_message_id === attempt.clientMessageId)
    if (!message) {
      return
    }
    if (attempt.file !== null || message.file || message.edited_at) {
      // History metadata is insufficient to confirm the original file checksum.
      // Repeating the original attempt also verifies a caption edited since sending.
      await submitMessage(attempt, message.id)
    } else if (message.text === attempt.text) {
      confirmSendAttempt(attempt, true)
    }
  }

  function confirmSendAttempt(attempt: SendAttempt, recovered: boolean) {
    unconfirmedSend = null
    sendError.value = null
    sendRecovered.value = recovered
    if (draft.value === attempt.text && selectedFile.value === attempt.file) {
      draft.value = ''
      selectedFile.value = null
    }
  }

  async function submitMessage(attempt: SendAttempt, recoveredMessageId?: number) {
    if (options.signal.aborted || !options.canSend() || isSending.value) {
      return
    }
    isSending.value = true
    sendError.value = null
    sendRecovered.value = false
    unconfirmedSend = null
    const { signal } = options
    try {
      const revision = options.getRevision()
      const result = await sendMessage(options.conversationId, attempt.text, attempt.clientMessageId, signal, attempt.file ?? undefined)
      if (signal.aborted) {
        return
      }
      if (result.status === 'session-expired') {
        options.onSessionExpired()
        return
      }
      if (result.status === 'sent') {
        if (result.message.sender_user_id !== options.currentUserId ||
          (recoveredMessageId !== undefined && result.message.id !== recoveredMessageId)) {
          throw new Error('Unexpected message sender or ID')
        }
        const applied = options.applySentMessage(result.message, revision, recoveredMessageId !== undefined)
        const needsReconciliation = typeof applied === 'boolean' ? applied : await applied
        if (signal.aborted) {
          return
        }
        confirmSendAttempt(attempt, recoveredMessageId !== undefined)
        if (needsReconciliation) {
          options.reconcileHistory()
        }
      } else {
        sendError.value = result.status
        if (result.status === 'deleted' && recoveredMessageId !== undefined) {
          await options.removeDeletedMessage(recoveredMessageId)
        }
      }
    } catch {
      if (!signal.aborted) {
        unconfirmedSend = attempt
        sendError.value = 'unconfirmed'
      }
    } finally {
      isSending.value = false
    }
  }

  return {
    draft,
    selectedFile,
    hasDraft,
    isSending: readonly(isSending),
    sendError: readonly(sendError),
    sendRecovered: readonly(sendRecovered),
    send,
    refreshHistory,
  }
}
