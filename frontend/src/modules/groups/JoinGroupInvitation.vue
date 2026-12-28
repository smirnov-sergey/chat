<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { joinGroupByInvite } from '../../api/conversations'

const props = defineProps<{ token: string }>()
const emit = defineEmits<{ joined: [conversationId: number]; dismiss: []; 'session-expired': [] }>()
const controller = new AbortController()
const isJoining = ref(false)
const error = ref<'invalid-link' | 'full' | 'unconfirmed' | null>(null)

const errors = {
  'invalid-link': 'Ссылка недействительна или отозвана.',
  full: 'В группе нет свободных мест.',
  unconfirmed: 'Не удалось подтвердить вступление. Попробуйте ещё раз.',
}

async function join() {
  if (isJoining.value) {
    return
  }

  isJoining.value = true
  error.value = null
  try {
    const result = await joinGroupByInvite(props.token, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result.status) {
      case 'joined':
        emit('joined', result.conversationId)
        break
      case 'session-expired':
        emit('session-expired')
        break
      default:
        error.value = result.status
    }
  } catch {
    if (!controller.signal.aborted) {
      error.value = 'unconfirmed'
    }
  } finally {
    isJoining.value = false
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <section aria-labelledby="join-group-title">
    <h2 id="join-group-title">Приглашение в группу</h2>
    <div class="join-group-actions">
      <button class="button button--primary" type="button" :disabled="isJoining || error === 'invalid-link'" @click="join">
        {{ isJoining ? 'Вступаем…' : 'Вступить в группу' }}
      </button>
      <button class="button" type="button" :disabled="isJoining" @click="emit('dismiss')">Отмена</button>
    </div>
    <p v-if="error" role="alert">{{ errors[error] }}</p>
  </section>
</template>

<style scoped>
.join-group-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin-block-end: 1rem;
}
</style>
