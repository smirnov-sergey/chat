<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import {
  listPendingGroupInvitations,
  respondToGroupInvitation,
  type GroupInvitation,
  type GroupInvitationAnswer,
} from '../../api/conversations'

type InvitationsState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; invitations: GroupInvitation[] }

const emit = defineEmits<{ 'session-expired': []; accepted: [] }>()
const state = ref<InvitationsState>({ status: 'loading' })
const controller = new AbortController()
const responding = ref(false)
const responseError = ref<'not-found' | 'conflict' | 'unconfirmed' | null>(null)

const responseErrors = {
  'not-found': 'Приглашение больше недоступно.',
  conflict: 'Группа заполнена или ответ на приглашение уже сохранён.',
  unconfirmed: 'Не удалось подтвердить ответ. Повторите тот же выбор.',
}

async function load() {
  state.value = { status: 'loading' }
  responseError.value = null
  try {
    const invitations = await listPendingGroupInvitations(controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (invitations === null) {
      emit('session-expired')
      return
    }
    state.value = { status: 'ready', invitations }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error' }
    }
  }
}

async function respond(conversationId: number, answer: GroupInvitationAnswer) {
  const current = state.value
  if (current.status !== 'ready' || responding.value) {
    return
  }

  responding.value = true
  responseError.value = null
  try {
    const result = await respondToGroupInvitation(conversationId, answer, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result !== 'saved') {
      responseError.value = result
      return
    }

    state.value = {
      status: 'ready',
      invitations: current.invitations.filter(
        (invitation) => invitation.conversation_id !== conversationId,
      ),
    }
    if (answer === 'accepted') {
      emit('accepted')
    }
  } catch {
    if (!controller.signal.aborted) {
      responseError.value = 'unconfirmed'
    }
  } finally {
    responding.value = false
  }
}

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section aria-labelledby="group-invitations-title">
    <h2 id="group-invitations-title">Приглашения в группы</h2>
    <p v-if="state.status === 'loading'" role="status">Загружаем приглашения…</p>
    <div v-else-if="state.status === 'error'">
      <p role="alert">Не удалось загрузить приглашения.</p>
      <button class="button" type="button" @click="load">Повторить</button>
    </div>
    <template v-else-if="state.status === 'ready'">
      <ul v-if="state.invitations.length">
        <li v-for="invitation in state.invitations" :key="invitation.conversation_id">
          <span>{{ invitation.group_name }}</span>
          <button
            class="button button--primary"
            type="button"
            :aria-label="`Принять приглашение в «${invitation.group_name}»`"
            :disabled="responding"
            @click="respond(invitation.conversation_id, 'accepted')"
          >
            Принять
          </button>
          <button
            class="button"
            type="button"
            :aria-label="`Отклонить приглашение в «${invitation.group_name}»`"
            :disabled="responding"
            @click="respond(invitation.conversation_id, 'declined')"
          >
            Отклонить
          </button>
        </li>
      </ul>
      <p v-else role="status">Нет входящих приглашений.</p>
      <p v-if="responseError" role="alert">{{ responseErrors[responseError] }}</p>
      <button
        v-if="responseError === 'not-found' || responseError === 'conflict'"
        class="button"
        type="button"
        @click="load"
      >
        Обновить приглашения
      </button>
    </template>
  </section>
</template>
