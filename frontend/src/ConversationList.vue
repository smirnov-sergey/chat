<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import {
  createDirectConversation,
  createPersonalConversation,
  listConversations,
  type ConversationSummary,
} from './api/conversations'

type ListState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; conversations: ConversationSummary[] }

const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<ListState>({ status: 'loading' })
const controller = new AbortController()
const selectedConversationId = ref<number | null>(null)
const selectedConversation = computed(() => {
  if (state.value.status === 'ready') {
    return state.value.conversations.find(
      (conversation) => conversation.id === selectedConversationId.value,
    )
  }
})
const recipientUsername = ref('')
const pendingAction = ref<'direct' | 'favorites' | null>(null)
const dialogFeedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const favoritesOpenFailed = ref(false)

const directErrors = {
  'invalid-recipient': 'Проверьте имя пользователя. Диалог с собой недоступен.',
  'not-found': 'Диалог недоступен. Проверьте имя пользователя собеседника.',
}

async function load() {
  state.value = { status: 'loading' }
  try {
    const conversations = await listConversations(controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (conversations === null) {
      emit('session-expired')
      return
    }
    state.value = { status: 'ready', conversations }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

async function startDialog() {
  if (pendingAction.value !== null || state.value.status !== 'ready') {
    return
  }

  pendingAction.value = 'direct'
  dialogFeedback.value = null
  try {
    const result = await createDirectConversation(recipientUsername.value, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result !== 'ready') {
      dialogFeedback.value = { role: 'alert', message: directErrors[result] }
      return
    }

    recipientUsername.value = ''
    dialogFeedback.value = { role: 'status', message: 'Диалог готов.' }
    await load()
  } catch {
    if (!controller.signal.aborted) {
      dialogFeedback.value = { role: 'alert', message: 'Не удалось начать диалог. Попробуйте ещё раз.' }
    }
  } finally {
    pendingAction.value = null
  }
}

async function openFavorites() {
  if (pendingAction.value !== null || state.value.status !== 'ready') {
    return
  }

  pendingAction.value = 'favorites'
  favoritesOpenFailed.value = false
  try {
    const conversationId = await createPersonalConversation(controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (conversationId === null) {
      emit('session-expired')
      return
    }

    selectedConversationId.value = conversationId
    await load()
  } catch {
    if (!controller.signal.aborted) {
      favoritesOpenFailed.value = true
    }
  } finally {
    pendingAction.value = null
  }
}

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section aria-labelledby="conversations-title">
    <h2 id="conversations-title">Переписки</h2>
    <p v-if="state.status === 'loading'" role="status">Загружаем переписки…</p>
    <div v-else-if="state.status === 'error'">
      <p role="alert">Не удалось загрузить переписки.</p>
      <button type="button" @click="load">Повторить</button>
    </div>
    <template v-else-if="state.status === 'ready'">
      <ul v-if="state.conversations.length">
        <li v-for="conversation in state.conversations" :key="conversation.id">
          <button
            type="button"
            :aria-current="conversation.id === selectedConversationId ? 'true' : undefined"
            :disabled="pendingAction === 'favorites'"
            @click="selectedConversationId = conversation.id"
          >
            {{ conversation.title }}
          </button>
        </li>
      </ul>
      <p v-else role="status">У вас пока нет переписок.</p>
      <template v-if="!state.conversations.some((conversation) => conversation.type === 'personal')">
        <button type="button" :disabled="pendingAction !== null" @click="openFavorites">
          {{ pendingAction === 'favorites' ? 'Открываем «Избранное»…' : 'Открыть «Избранное»' }}
        </button>
        <p v-if="favoritesOpenFailed" role="alert">
          Не удалось открыть «Избранное». Попробуйте ещё раз.
        </p>
      </template>
    </template>
    <form @submit.prevent="startDialog">
      <label for="recipient-username">Имя пользователя собеседника</label>
      <input
        id="recipient-username"
        v-model="recipientUsername"
        name="recipient_username"
        :disabled="pendingAction === 'direct'"
        required
      />
      <button type="submit" :disabled="pendingAction !== null || state.status !== 'ready'">
        {{ pendingAction === 'direct' ? 'Открываем диалог…' : 'Начать диалог' }}
      </button>
      <p v-if="dialogFeedback" :role="dialogFeedback.role">{{ dialogFeedback.message }}</p>
    </form>
  </section>
  <ConversationHistory
    v-if="selectedConversation"
    :key="selectedConversation.id"
    :conversation-id="selectedConversation.id"
    :title="selectedConversation.title"
    @session-expired="emit('session-expired')"
  />
</template>
