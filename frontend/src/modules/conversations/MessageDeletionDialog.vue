<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId, useTemplateRef } from 'vue'
import type { ConversationSummary } from './api'
import type { MessageDeletionScope } from './messagesApi'

const props = defineProps<{
  conversationType: ConversationSummary['type']
  pending?: boolean
  error?: string
}>()
const emit = defineEmits<{ confirm: [scope: MessageDeletionScope]; cancel: [] }>()
const dialog = useTemplateRef('dialog')
const titleId = useId()
const scope = ref<MessageDeletionScope>('self')

function confirm() {
  if (!props.pending) {
    emit('confirm', props.conversationType === 'personal' ? 'all' : scope.value)
  }
}

function cancel() {
  if (!props.pending) {
    emit('cancel')
  }
}

onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog
    ref="dialog"
    class="message-deletion-dialog"
    :aria-labelledby="titleId"
    @cancel.prevent="cancel"
    @keydown.esc.stop
  >
    <form class="message-deletion-form" @submit.prevent="confirm">
      <h2 :id="titleId">Удалить сообщение?</h2>
      <p v-if="conversationType === 'personal'">Сообщение будет удалено из «Избранного» без возможности восстановления.</p>
      <fieldset v-else class="message-deletion-options" :disabled="pending">
        <legend>Для кого</legend>
        <label>
          <input v-model="scope" type="radio" name="scope" value="self" />
          <span>У себя</span>
        </label>
        <label>
          <input v-model="scope" type="radio" name="scope" value="all" />
          <span>У всех</span>
        </label>
        <p v-if="scope === 'all'" class="field-hint">Сообщение исчезнет у всех участников переписки без возможности восстановления.</p>
        <p v-else class="field-hint">Сообщение исчезнет из вашей истории во всех сессиях.</p>
      </fieldset>
      <p v-if="error" role="alert">{{ error }}</p>
      <div class="message-deletion-actions">
        <button class="button" type="button" :disabled="pending" autofocus @click="cancel">Отмена</button>
        <button class="button button--danger" type="submit" :disabled="pending">
          {{ pending ? 'Удаляем…' : 'Удалить' }}
        </button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.message-deletion-dialog {
  box-sizing: border-box;
  width: min(24rem, calc(100% - 2rem));
  max-block-size: calc(100dvh - 2rem);
  padding: 1.25rem;
  border: 1px solid var(--color-border);
  border-radius: 0.875rem;
  background: var(--color-surface);
  color: var(--color-text);
  overflow: auto;
}

.message-deletion-dialog::backdrop {
  background: rgb(35 51 45 / 45%);
}

.message-deletion-form,
.message-deletion-options {
  display: grid;
  gap: 0.75rem;
}

.message-deletion-form h2 {
  margin: 0;
  font-size: 1.125rem;
}

.message-deletion-form p {
  margin: 0;
}

.message-deletion-options {
  min-width: 0;
  margin: 0;
  padding: 0.75rem;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
}

.message-deletion-options label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  cursor: pointer;
}

.message-deletion-options input {
  accent-color: var(--color-accent);
}

.message-deletion-form [role='alert'] {
  color: var(--color-danger);
}

.message-deletion-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.5rem;
}
</style>
