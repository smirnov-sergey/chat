<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { createGroupInvite } from './api/conversations'

const props = defineProps<{ conversationId: number }>()
const emit = defineEmits<{ 'session-expired': []; forbidden: [] }>()
const controller = new AbortController()
const inviteLink = ref('')
const isCreating = ref(false)
const creationFailed = ref(false)
const copyStatus = ref<'copied' | 'failed' | null>(null)

async function createLink() {
  if (isCreating.value) {
    return
  }

  isCreating.value = true
  inviteLink.value = ''
  creationFailed.value = false
  copyStatus.value = null
  try {
    const result = await createGroupInvite(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result.status === 'session-expired') {
      emit('session-expired')
    } else if (result.status === 'forbidden') {
      emit('forbidden')
    } else if (result.status === 'created') {
      const url = new URL('/', window.location.origin)
      url.hash = new URLSearchParams({ invite: result.token }).toString()
      inviteLink.value = url.href
    }
  } catch {
    if (!controller.signal.aborted) {
      creationFailed.value = true
    }
  } finally {
    isCreating.value = false
  }
}

async function copyLink() {
  const link = inviteLink.value
  try {
    await navigator.clipboard.writeText(link)
    if (inviteLink.value === link) {
      copyStatus.value = 'copied'
    }
  } catch {
    if (inviteLink.value === link) {
      copyStatus.value = 'failed'
    }
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <section class="group-invite-link" aria-labelledby="group-invite-link-title">
    <h3 id="group-invite-link-title">Приглашение по ссылке</h3>
    <p>Новая ссылка заменяет предыдущую.</p>
    <button type="button" :disabled="isCreating" @click="createLink">Создать ссылку</button>
    <p v-if="creationFailed" role="alert">Не удалось получить ссылку. Попробуйте выпустить новую.</p>
    <template v-if="inviteLink">
      <label for="group-invite-link">Ссылка для приглашения</label>
      <input id="group-invite-link" type="text" :value="inviteLink" readonly />
      <button type="button" @click="copyLink">Скопировать ссылку</button>
      <p v-if="copyStatus === 'copied'" role="status">Ссылка скопирована.</p>
      <p v-if="copyStatus === 'failed'" role="alert">Выделите ссылку и скопируйте её вручную.</p>
    </template>
  </section>
</template>

<style scoped>
.group-invite-link {
  display: grid;
  gap: 0.375rem;
  margin-block-start: 1.5rem;
}

.group-invite-link p,
.group-invite-link h3 {
  margin: 0;
}

input {
  min-width: 0;
}

button {
  justify-self: start;
}
</style>
