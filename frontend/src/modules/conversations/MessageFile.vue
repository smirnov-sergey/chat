<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getConversationMessageFileUrl, type ConversationMessageFile } from './messagesApi'
import { formatMessageFileSize, getMessageFileLabel, isMessageImage } from './messageFile'

const props = defineProps<{
  conversationId: number
  messageId: number
  file: ConversationMessageFile
}>()

const maxImageSide = 320
const fileUrl = computed(() => getConversationMessageFileUrl(props.conversationId, props.messageId, props.file.id))
const isImage = computed(() => isMessageImage(props.file.mime_type))
const fileLabel = computed(() => getMessageFileLabel(props.file.mime_type))
const status = ref<'loading' | 'ready' | 'error'>('loading')
const imageSize = computed(() => {
  const { image_width: width, image_height: height } = props.file.metadata
  if (!width || !height || width < 1 || height < 1) {
    return undefined
  }

  const scale = Math.min(1, maxImageSide / width, maxImageSide / height)
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  }
})

watch(fileUrl, () => { status.value = 'loading' })
</script>

<template>
  <div v-if="isImage" class="message-image">
    <a
      v-if="status !== 'error'"
      class="message-image-preview"
      :href="fileUrl"
      :aria-label="`Открыть изображение ${file.filename}`"
      :aria-busy="status === 'loading'"
      target="_blank"
      rel="noopener noreferrer"
    >
      <img
        :key="fileUrl"
        :src="fileUrl"
        :alt="file.filename"
        :width="imageSize?.width"
        :height="imageSize?.height"
        loading="lazy"
        decoding="async"
        @load="status = 'ready'"
        @error="status = 'error'"
      />
      <span v-if="status === 'loading'" class="message-image-loading" role="status">Загрузка…</span>
    </a>
    <p v-else class="message-image-error" role="status">Изображение недоступно.</p>
    <a class="message-image-download" :href="fileUrl" :download="file.filename" :aria-label="`Скачать ${file.filename}`">
      Скачать
    </a>
  </div>
  <div v-else-if="fileLabel" class="message-document">
    <p class="message-document-name">{{ file.filename }}</p>
    <p class="message-document-details">{{ fileLabel }} · {{ formatMessageFileSize(file.size) }}</p>
    <a class="message-document-download" :href="fileUrl" :download="file.filename" :aria-label="`Скачать ${file.filename}`">
      Скачать
    </a>
  </div>
</template>

<style scoped>
.message-image {
  min-width: 0;
  max-width: 100%;
}

.message-image-preview {
  position: relative;
  display: block;
  width: fit-content;
  max-width: 100%;
  border-radius: 0.5rem;
  background: var(--color-disabled-surface);
}

.message-image-preview img {
  display: block;
  max-width: min(100%, 320px);
  max-height: 320px;
  height: auto;
  border-radius: inherit;
  object-fit: contain;
}

.message-image-loading {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  overflow: hidden;
  white-space: nowrap;
  color: var(--color-text-muted);
  font-size: 0.75rem;
}

.message-image-error {
  color: var(--color-text-muted);
}

.message-document {
  display: grid;
  justify-items: start;
  min-width: 0;
  max-width: 100%;
  gap: 0.125rem;
  padding: 0.5rem;
  border: 1px solid var(--color-border);
  border-radius: 0.5rem;
  background: var(--color-surface);
}

.message-document-name {
  margin: 0;
  max-width: 100%;
  overflow-wrap: anywhere;
  font-weight: 600;
}

.message-document-details {
  margin: 0;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.message-image-download,
.message-document-download {
  display: inline-block;
  padding: 0.25rem 0;
  color: var(--color-accent-strong);
  font-size: 0.8125rem;
}

.message-image a:focus-visible,
.message-document a:focus-visible {
  outline: 2px solid var(--color-accent);
  outline-offset: 2px;
}
</style>
