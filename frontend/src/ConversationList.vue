<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import ConversationHistory from './ConversationHistory.vue'
import {
  createDirectConversation,
  createGroupConversation,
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
let activeListRequest: AbortController | undefined
const refreshFailed = ref(false)
const selectedConversationId = ref<number | null>(null)
const selectedConversation = computed(() => {
  if (state.value.status === 'ready') {
    return state.value.conversations.find(
      (conversation) => conversation.id === selectedConversationId.value,
    )
  }
})
const recipientUsername = ref('')
const pendingAction = ref<'direct' | 'favorites' | 'group' | null>(null)
const dialogFeedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const favoritesOpenFailed = ref(false)
const groupName = ref('')
const groupInvitees = ref('')
const groupError = ref<
  'invitee-count' | 'invalid-group' | 'invitee-not-found' | 'unconfirmed' | null
>(null)

const directErrors = {
  'invalid-recipient': 'Проверьте имя пользователя. Диалог с собой недоступен.',
  'not-found': 'Диалог недоступен. Проверьте имя пользователя собеседника.',
}

const groupErrors = {
  'invitee-count': 'Укажите от 1 до 49 приглашённых пользователей.',
  'invalid-group': 'Проверьте название и имена пользователей. Укажите каждого приглашённого один раз.',
  'invitee-not-found': 'Один или несколько приглашённых пользователей не найдены.',
  unconfirmed: 'Не удалось подтвердить создание группы. Перед повтором обновите список переписок.',
}

async function load() {
  activeListRequest?.abort()
  const request = new AbortController()
  activeListRequest = request
  refreshFailed.value = false
  if (state.value.status !== 'ready') {
    state.value = { status: 'loading' }
  }

  try {
    const conversations = await listConversations(request.signal)
    if (request.signal.aborted) {
      return
    }
    if (conversations === null) {
      emit('session-expired')
      return
    }
    state.value = { status: 'ready', conversations }
  } catch {
    if (request.signal.aborted) {
      return
    }
    if (state.value.status === 'ready') {
      refreshFailed.value = true
    } else {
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

async function openNewConversation(action: 'favorites' | 'group') {
  if (pendingAction.value !== null || state.value.status !== 'ready') {
    return
  }

  const usernames =
    action === 'group'
      ? groupInvitees.value.split(/[,\n]/).map((username) => username.trim()).filter(Boolean)
      : []
  if (action === 'group' && (usernames.length === 0 || usernames.length > 49)) {
    groupError.value = 'invitee-count'
    return
  }

  pendingAction.value = action
  if (action === 'favorites') {
    favoritesOpenFailed.value = false
  } else {
    groupError.value = null
  }

  try {
    const result =
      action === 'favorites'
        ? await createPersonalConversation(controller.signal)
        : await createGroupConversation({ name: groupName.value, usernames }, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === null) {
      emit('session-expired')
      return
    }
    if (typeof result === 'string') {
      groupError.value = result
      return
    }

    if (action === 'group') {
      groupName.value = ''
      groupInvitees.value = ''
    }
    selectedConversationId.value = result
    await load()
  } catch {
    if (!controller.signal.aborted) {
      if (action === 'favorites') {
        favoritesOpenFailed.value = true
      } else {
        groupError.value = 'unconfirmed'
      }
    }
  } finally {
    pendingAction.value = null
  }
}

onMounted(load)
onUnmounted(() => {
  controller.abort()
  activeListRequest?.abort()
})
defineExpose({ refresh: load })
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
      <div v-if="refreshFailed">
        <p role="alert">Не удалось обновить переписки.</p>
        <button type="button" @click="load">Повторить</button>
      </div>
      <ul v-if="state.conversations.length">
        <li v-for="conversation in state.conversations" :key="conversation.id">
          <button
            type="button"
            :aria-current="conversation.id === selectedConversationId ? 'true' : undefined"
            :disabled="pendingAction === 'favorites' || pendingAction === 'group'"
            @click="selectedConversationId = conversation.id"
          >
            {{ conversation.title }}
          </button>
        </li>
      </ul>
      <p v-else role="status">У вас пока нет переписок.</p>
      <template v-if="!state.conversations.some((conversation) => conversation.type === 'personal')">
        <button
          type="button"
          :disabled="pendingAction !== null"
          @click="openNewConversation('favorites')"
        >
          {{ pendingAction === 'favorites' ? 'Открываем «Избранное»…' : 'Открыть «Избранное»' }}
        </button>
        <p v-if="favoritesOpenFailed" role="alert">
          Не удалось открыть «Избранное». Попробуйте ещё раз.
        </p>
      </template>
    </template>
    <form aria-label="Начать прямой диалог" @submit.prevent="startDialog">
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
    <form aria-labelledby="create-group-title" @submit.prevent="openNewConversation('group')">
      <h3 id="create-group-title">Новая группа</h3>
      <label for="group-name">Название группы</label>
      <input id="group-name" v-model="groupName" :disabled="pendingAction === 'group'" required />
      <label for="group-invitees">Имена пользователей для приглашения</label>
      <textarea
        id="group-invitees"
        v-model="groupInvitees"
        aria-describedby="group-invitees-hint"
        :disabled="pendingAction === 'group'"
        required
      ></textarea>
      <small id="group-invitees-hint">От 1 до 49 имён через запятую или по одному на строку.</small>
      <button type="submit" :disabled="pendingAction !== null || state.status !== 'ready'">
        {{ pendingAction === 'group' ? 'Создаём группу…' : 'Создать группу' }}
      </button>
      <p v-if="groupError" role="alert">{{ groupErrors[groupError] }}</p>
      <button
        v-if="groupError === 'unconfirmed' && state.status === 'ready'"
        type="button"
        :disabled="pendingAction !== null"
        @click="load"
      >
        Обновить список переписок
      </button>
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
