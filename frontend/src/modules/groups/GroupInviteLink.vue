<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { createGroupInvite, revokeGroupInvite } from '../../api/conversations'

const props = defineProps<{ conversationId: number }>()
const emit = defineEmits<{ 'session-expired': []; forbidden: [] }>()
const controller = new AbortController()
const inviteLink = ref('')
const pendingAction = ref<'create' | 'revoke' | null>(null)
const creationFailed = ref(false)
const copyStatus = ref<'copied' | 'failed' | null>(null)
const revokeStatus = ref<'revoked' | 'failed' | null>(null)

async function createLink() {
  if (pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'create'
  inviteLink.value = ''
  creationFailed.value = false
  copyStatus.value = null
  revokeStatus.value = null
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
    pendingAction.value = null
  }
}

async function revokeLink() {
  if (pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'revoke'
  creationFailed.value = false
  revokeStatus.value = null
  try {
    const result = await revokeGroupInvite(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        emit('forbidden')
        break
      case 'revoked':
        inviteLink.value = ''
        copyStatus.value = null
        revokeStatus.value = 'revoked'
    }
  } catch {
    if (!controller.signal.aborted) {
      revokeStatus.value = 'failed'
    }
  } finally {
    pendingAction.value = null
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
    <div class="group-invite-link-actions">
      <button class="button" type="button" :disabled="pendingAction !== null" @click="createLink">
        Создать ссылку
      </button>
      <button class="button group-danger-action" type="button" :disabled="pendingAction !== null" @click="revokeLink">
        {{ pendingAction === 'revoke' ? 'Отзываем ссылку…' : 'Отозвать ссылку' }}
      </button>
    </div>
    <p v-if="creationFailed" role="alert">Не удалось получить ссылку. Попробуйте выпустить новую.</p>
    <p v-if="revokeStatus === 'revoked'" role="status">Приглашение по ссылке отключено.</p>
    <p v-if="revokeStatus === 'failed'" role="alert">Не удалось подтвердить отзыв ссылки. Попробуйте ещё раз.</p>
    <template v-if="inviteLink">
      <label class="field-label" for="group-invite-link">Ссылка для приглашения</label>
      <input id="group-invite-link" class="field" type="text" :value="inviteLink" readonly />
      <button class="button" type="button" :disabled="pendingAction !== null" @click="copyLink">Скопировать ссылку</button>
      <p v-if="copyStatus === 'copied'" role="status">Ссылка скопирована.</p>
      <p v-if="copyStatus === 'failed'" role="alert">Выделите ссылку и скопируйте её вручную.</p>
    </template>
  </section>
</template>

<style scoped>
.group-invite-link-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

@media (max-width: 760px) {
  .group-invite-link-actions {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .group-invite-link-actions button {
    width: 100%;
  }
}
</style>
