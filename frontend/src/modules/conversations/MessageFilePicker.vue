<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'

const props = defineProps<{
  file: File | null
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:file': [file: File | null] }>()

const fileInput = useTemplateRef('fileInput')
const previewUrl = ref<string | null>(null)
const selectionError = ref('')
const previewFailed = ref(false)
const sizeFormatter = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })

const fileSize = computed(() => {
  if (props.file === null) {
    return ''
  }

  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ']
  let value = props.file.size
  let unitIndex = 0
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024
    unitIndex += 1
  }
  return `${sizeFormatter.format(value)} ${units[unitIndex]}`
})

watch(() => props.file, (file, _, onCleanup) => {
  previewUrl.value = null
  previewFailed.value = false
  selectionError.value = ''
  if (file !== null) {
    const url = URL.createObjectURL(file)
    previewUrl.value = url
    onCleanup(() => URL.revokeObjectURL(url))
  }
}, { immediate: true })

function selectFile(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (props.disabled || !file) {
    return
  }

  if (file.size === 0 || !/\.(jpe?g|png)$/i.test(file.name)) {
    selectionError.value = 'Выберите непустой файл JPEG или PNG.'
    return
  }

  selectionError.value = ''
  emit('update:file', file)
}

function removeFile() {
  if (!props.disabled) {
    emit('update:file', null)
  }
}
</script>

<template>
  <div class="message-file-picker">
    <input
      ref="fileInput"
      type="file"
      accept=".jpg,.jpeg,.png"
      :disabled="disabled"
      hidden
      @change="selectFile"
    />
    <div v-if="file" class="message-file-selection">
      <img
        v-if="previewUrl && !previewFailed"
        :key="previewUrl"
        class="message-file-preview"
        :src="previewUrl"
        :alt="file.name"
        decoding="async"
        @error="previewFailed = true"
      />
      <div class="message-file-details" aria-live="polite">
        <span class="message-file-name">{{ file.name }}</span>
        <span class="message-file-size">{{ fileSize }}</span>
        <span v-if="previewFailed" class="field-hint">Предпросмотр недоступен.</span>
      </div>
      <button class="button" type="button" :disabled="disabled" aria-label="Убрать изображение" @click="removeFile">
        Убрать
      </button>
    </div>
    <button class="button" type="button" :disabled="disabled" @click="fileInput?.click()">
      {{ file ? 'Выбрать другое фото' : 'Прикрепить фото' }}
    </button>
    <p v-if="selectionError" class="message-file-error" role="alert">{{ selectionError }}</p>
  </div>
</template>

<style scoped>
.message-file-picker {
  display: grid;
  min-width: 0;
  gap: 0.375rem;
  justify-items: start;
}

.message-file-selection {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  width: 100%;
  min-width: 0;
  gap: 0.5rem;
}

.message-file-preview {
  flex: none;
  width: 4.5rem;
  height: 4.5rem;
  border-radius: 0.5rem;
  object-fit: contain;
  background: var(--color-disabled-surface);
}

.message-file-details {
  display: grid;
  flex: 1 1 6rem;
  min-width: 0;
  gap: 0.125rem;
}

.message-file-name {
  overflow-wrap: anywhere;
  font-size: 0.875rem;
}

.message-file-size {
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.message-file-error {
  margin: 0;
  color: var(--color-danger);
  font-size: 0.875rem;
}

@media (max-width: 760px) {
  .message-file-picker .button {
    min-height: 2.75rem;
  }
}
</style>
