<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { listGroupMembers, removeGroupMember, type GroupMember } from './api/conversations'

type MembersState =
  | { status: 'idle' | 'loading' }
  | { status: 'ready'; members: GroupMember[] }
  | { status: 'error'; message: string }

const props = defineProps<{ conversationId: number; ownerId: number }>()
const emit = defineEmits<{ 'session-expired': []; forbidden: [] }>()
const state = ref<MembersState>({ status: 'idle' })
const selectedMember = ref<GroupMember | null>(null)
const isRemoving = ref(false)
const feedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const controller = new AbortController()

async function load() {
  if (state.value.status === 'loading') {
    return
  }

  state.value = { status: 'loading' }
  chooseMember(null)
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

function chooseMember(member: GroupMember | null) {
  selectedMember.value = member
  feedback.value = null
}

async function removeMember() {
  const member = selectedMember.value
  const list = state.value
  if (member === null || member.user_id === props.ownerId || list.status !== 'ready' || isRemoving.value) {
    return
  }

  isRemoving.value = true
  feedback.value = null
  try {
    const result = await removeGroupMember(props.conversationId, member.user_id, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'removed':
        state.value = {
          status: 'ready',
          members: list.members.filter((item) => item.user_id !== member.user_id),
        }
        selectedMember.value = null
        feedback.value = { role: 'status', message: `Участник ${member.username} исключён.` }
        break
      case 'not-found':
        await load()
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        emit('forbidden')
        break
      case 'owner-cannot-leave':
        feedback.value = { role: 'alert', message: 'Владельца группы нельзя исключить.' }
    }
  } catch {
    if (!controller.signal.aborted) {
      feedback.value = { role: 'alert', message: 'Не удалось подтвердить исключение. Попробуйте ещё раз.' }
    }
  } finally {
    isRemoving.value = false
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
            <div v-if="selectedMember?.user_id === member.user_id">
              <p>Исключить {{ member.username }} из группы?</p>
              <button type="button" :disabled="isRemoving" @click="removeMember">
                {{ isRemoving ? 'Исключаем…' : 'Подтвердить исключение' }}
              </button>
              <button type="button" :disabled="isRemoving" @click="chooseMember(null)">Отмена</button>
            </div>
            <button
              v-else
              type="button"
              :aria-label="`Исключить ${member.username}`"
              :disabled="isRemoving"
              @click="chooseMember(member)"
            >
              Исключить
            </button>
          </template>
        </li>
      </ul>
      <button type="button" :disabled="isRemoving" @click="load">Обновить список</button>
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
