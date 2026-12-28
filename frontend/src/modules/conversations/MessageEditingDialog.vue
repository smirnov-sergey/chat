<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, useTemplateRef } from 'vue'

const props = defineProps<{
  initialText: string
  hasFile?: boolean
  pending?: boolean
  error?: string
}>()
const emit = defineEmits<{ confirm: [text: string]; cancel: [] }>()
const dialog = useTemplateRef('dialog')
const textField = useTemplateRef('textField')
const titleId = useId()
const textId = useId()
const hintId = useId()
const errorId = useId()
const draft = ref(props.initialText)
const characterCount = computed(() => Array.from(draft.value).length)
const invalidText = computed(() => characterCount.value > 4000 || draft.value.includes('\0') ||
  (/^\p{White_Space}*$/u.test(draft.value) && !(props.hasFile && draft.value === '')))
const canSave = computed(() => !props.pending && !invalidText.value && draft.value !== props.initialText)

function confirm() {
  if (canSave.value) {
    emit('confirm', draft.value)
  }
}

function cancel() {
  if (!props.pending) {
    emit('cancel')
  }
}

onMounted(() => {
  dialog.value?.showModal()
  textField.value?.focus()
})
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog
    ref="dialog"
    class="message-editing-dialog"
    :aria-labelledby="titleId"
    @cancel.prevent="cancel"
    @keydown.esc.stop
  >
    <form class="message-editing-form" @submit.prevent="confirm">
      <h2 :id="titleId">Редактировать сообщение</h2>
      <div class="message-editing-field">
        <label class="field-label" :for="textId">{{ hasFile ? 'Подпись (необязательно)' : 'Текст сообщения' }}</label>
        <textarea
          :id="textId"
          ref="textField"
          v-model="draft"
          class="field"
          rows="5"
          autofocus
          :disabled="pending"
          :aria-invalid="invalidText || undefined"
          :aria-describedby="invalidText ? `${hintId} ${errorId}` : hintId"
        />
        <p :id="hintId" class="field-hint">{{ characterCount }} / 4000 символов</p>
      </div>
      <p v-if="invalidText" :id="errorId" role="alert">{{ hasFile ? 'Введите до 4000 символов. Подпись должна содержать текст без нулевых символов или быть пустой.' : 'Введите от 1 до 4000 символов. Сообщение должно содержать текст без нулевых символов.' }}</p>
      <p v-else-if="error" role="alert">{{ error }}</p>
      <div class="message-editing-actions">
        <button class="button" type="button" :disabled="pending" @click="cancel">Отмена</button>
        <button class="button button--primary" type="submit" :disabled="!canSave">
          {{ pending ? 'Сохраняем…' : 'Сохранить' }}
        </button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.message-editing-dialog {
  box-sizing: border-box;
  width: min(32rem, calc(100% - 2rem));
  max-block-size: calc(100dvh - 2rem);
  padding: 1.25rem;
  border: 1px solid var(--color-border);
  border-radius: 0.875rem;
  background: var(--color-surface);
  color: var(--color-text);
  overflow: auto;
}

.message-editing-dialog::backdrop {
  background: rgb(35 51 45 / 45%);
}

.message-editing-form,
.message-editing-field {
  display: grid;
  gap: 0.75rem;
}

.message-editing-field {
  gap: 0.375rem;
  min-width: 0;
}

.message-editing-form h2 {
  margin: 0;
  font-size: 1.125rem;
}

.message-editing-form p {
  margin: 0;
}

.message-editing-field textarea {
  resize: vertical;
}

.message-editing-form [role='alert'] {
  color: var(--color-danger);
}

.message-editing-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.5rem;
}
</style>
