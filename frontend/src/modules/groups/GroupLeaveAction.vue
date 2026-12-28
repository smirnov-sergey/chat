<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { removeGroupMember } from '../../api/conversations'

const props = defineProps<{ conversationId: number; currentUserId: number }>()
const emit = defineEmits<{ left: [conversationId: number]; 'session-expired': [] }>()
const controller = new AbortController()
const isConfirming = ref(false)
const isLeaving = ref(false)
const error = ref('')
const leaveFailed = 'Не удалось подтвердить выход. Попробуйте ещё раз.'

function cancel() {
  isConfirming.value = false
  error.value = ''
}

async function leave() {
  if (isLeaving.value) {
    return
  }

  isLeaving.value = true
  error.value = ''
  try {
    const result = await removeGroupMember(props.conversationId, props.currentUserId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'removed':
      case 'not-found':
        emit('left', props.conversationId)
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        error.value = leaveFailed
        break
      case 'owner-cannot-leave':
        error.value = 'Чтобы выйти из группы, сначала передайте владение другому участнику.'
    }
  } catch {
    if (!controller.signal.aborted) {
      error.value = leaveFailed
    }
  } finally {
    isLeaving.value = false
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <div class="group-leave" :class="{ 'group-leave-confirm': isConfirming }">
    <button v-if="!isConfirming" class="button group-danger-action" type="button" @click="isConfirming = true">
      Выйти из группы
    </button>
    <template v-else>
      <p>После выхода переписка станет недоступна.</p>
      <div class="group-leave-actions">
        <button class="button button--danger" type="button" :disabled="isLeaving" @click="leave">
          {{ isLeaving ? 'Выходим…' : 'Подтвердить выход' }}
        </button>
        <button class="button" type="button" :disabled="isLeaving" @click="cancel">Отмена</button>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
    </template>
  </div>
</template>

<style scoped>
.group-leave-confirm {
  display: grid;
  gap: 0.5rem;
  padding: 0.75rem;
  border-radius: 0.625rem;
  background: var(--color-danger-surface);
}

.group-leave-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

@media (max-width: 760px) {
  .group-leave-actions {
    display: grid;
  }

  .group-leave button {
    width: 100%;
  }
}
</style>
