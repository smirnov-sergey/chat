<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import {
  listGroupMembers,
  removeGroupMember,
  transferGroupOwnership,
  type GroupMember,
} from './api/conversations'

type MembersState =
  | { status: 'idle' | 'loading' }
  | { status: 'ready'; members: GroupMember[] }
  | { status: 'error'; message: string }

type MemberAction = { member: GroupMember; type: 'remove' | 'transfer' }

const props = defineProps<{ conversationId: number; ownerId: number }>()
const emit = defineEmits<{
  'session-expired': []
  forbidden: [message: string]
  'ownership-transferred': [member: GroupMember]
}>()
const state = ref<MembersState>({ status: 'idle' })
const selection = ref<MemberAction | null>(null)
const isSubmitting = ref(false)
const feedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const controller = new AbortController()

async function load() {
  if (state.value.status === 'loading') {
    return
  }

  state.value = { status: 'loading' }
  chooseAction(null)
  try {
    const result = await listGroupMembers(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Список участников недоступен.' }
    } else {
      state.value = { status: 'ready', members: result }
    }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось загрузить список участников.' }
    }
  }
}

function chooseAction(action: MemberAction | null) {
  selection.value = action
  feedback.value = null
}

async function submitAction() {
  const action = selection.value
  const list = state.value
  if (action === null || action.member.user_id === props.ownerId || list.status !== 'ready' || isSubmitting.value) {
    return
  }

  const { member, type } = action
  isSubmitting.value = true
  feedback.value = null
  try {
    const result = type === 'remove'
      ? await removeGroupMember(props.conversationId, member.user_id, controller.signal)
      : await transferGroupOwnership(props.conversationId, member.user_id, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'removed':
        state.value = {
          status: 'ready',
          members: list.members.filter((item) => item.user_id !== member.user_id),
        }
        selection.value = null
        feedback.value = { role: 'status', message: `Участник ${member.username} исключён.` }
        break
      case 'transferred':
        emit('ownership-transferred', member)
        break
      case 'not-found':
        await load()
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        emit('forbidden', type === 'remove'
          ? 'Исключать участников может только владелец группы.'
          : 'Передавать владение может только владелец группы.')
        break
      case 'owner-cannot-leave':
        feedback.value = { role: 'alert', message: 'Владельца группы нельзя исключить.' }
    }
  } catch {
    if (!controller.signal.aborted) {
      feedback.value = {
        role: 'alert',
        message: type === 'remove'
          ? 'Не удалось подтвердить исключение. Попробуйте ещё раз.'
          : 'Не удалось подтвердить передачу владения. Попробуйте ещё раз.',
      }
    }
  } finally {
    isSubmitting.value = false
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <section class="group-members" aria-labelledby="group-members-title">
    <h3 id="group-members-title">Участники группы</h3>
    <button v-if="state.status === 'idle'" type="button" @click="load">Показать участников</button>
    <p v-else-if="state.status === 'loading'" role="status">Загружаем участников…</p>
    <template v-else-if="state.status === 'ready'">
      <ul>
        <li v-for="member in state.members" :key="member.user_id">
          <span>{{ member.username }}<span v-if="member.user_id === ownerId"> (владелец)</span></span>
          <template v-if="member.user_id !== ownerId">
            <div v-if="selection?.member.user_id === member.user_id">
              <p v-if="selection.type === 'remove'">Исключить {{ member.username }} из группы?</p>
              <p v-else>Передать владение группой пользователю {{ member.username }}? Вы останетесь участником.</p>
              <button type="button" :disabled="isSubmitting" @click="submitAction">
                {{ selection.type === 'remove' ? 'Подтвердить исключение' : 'Подтвердить передачу' }}
              </button>
              <button type="button" :disabled="isSubmitting" @click="chooseAction(null)">Отмена</button>
            </div>
            <template v-else>
              <button
                type="button"
                :aria-label="`Исключить ${member.username}`"
                :disabled="isSubmitting"
                @click="chooseAction({ member, type: 'remove' })"
              >
                Исключить
              </button>
              <button
                type="button"
                :aria-label="`Передать владение пользователю ${member.username}`"
                :disabled="isSubmitting"
                @click="chooseAction({ member, type: 'transfer' })"
              >
                Передать владение
              </button>
            </template>
          </template>
        </li>
      </ul>
      <button type="button" :disabled="isSubmitting" @click="load">Обновить список</button>
      <p v-if="feedback" :role="feedback.role">{{ feedback.message }}</p>
    </template>
    <template v-else-if="state.status === 'error'">
      <p role="alert">{{ state.message }}</p>
      <button type="button" @click="load">Повторить</button>
    </template>
  </section>
</template>

<style scoped>
.group-members {
  margin-block-start: 1.5rem;
}

li + li {
  margin-block-start: 0.5rem;
}

li > button,
li button + button {
  margin-inline-start: 0.5rem;
}
</style>
