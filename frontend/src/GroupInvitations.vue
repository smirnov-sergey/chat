<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { listPendingGroupInvitations, type GroupInvitation } from './api/conversations'

type InvitationsState =
  | { status: 'loading' | 'error' }
  | { status: 'ready'; invitations: GroupInvitation[] }

const emit = defineEmits<{ 'session-expired': [] }>()
const state = ref<InvitationsState>({ status: 'loading' })
const controller = new AbortController()

async function load() {
  state.value = { status: 'loading' }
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

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section aria-labelledby="group-invitations-title">
    <h2 id="group-invitations-title">Приглашения в группы</h2>
    <p v-if="state.status === 'loading'" role="status">Загружаем приглашения…</p>
    <div v-else-if="state.status === 'error'">
      <p role="alert">Не удалось загрузить приглашения.</p>
      <button type="button" @click="load">Повторить</button>
    </div>
    <template v-else-if="state.status === 'ready'">
      <ul v-if="state.invitations.length">
        <li v-for="invitation in state.invitations" :key="invitation.conversation_id">
          {{ invitation.group_name }}
        </li>
      </ul>
      <p v-else role="status">Нет входящих приглашений.</p>
    </template>
  </section>
</template>
