<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { listGroupMembers, type GroupMember } from './api/conversations'

type MembersState =
  | { status: 'idle' | 'loading' }
  | { status: 'ready'; members: GroupMember[] }
  | { status: 'error'; message: string }

const props = defineProps<{ conversationId: number; ownerId: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<MembersState>({ status: 'idle' })
const controller = new AbortController()

async function load() {
  if (state.value.status === 'loading') {
    return
  }

  state.value = { status: 'loading' }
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
          {{ member.username }}<span v-if="member.user_id === ownerId"> (владелец)</span>
        </li>
      </ul>
      <button type="button" @click="load">Обновить список</button>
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
</style>
