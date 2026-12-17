<script setup lang="ts">
import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import { deleteUserPhoto, getUserPhoto, uploadUserPhoto } from './api/profile'

type PhotoState =
  | { status: 'loading' | 'missing' | 'error' }
  | { status: 'ready'; url: string }

const props = defineProps<{ userId: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const controller = new AbortController()
const photo = ref<PhotoState>({ status: 'loading' })
const photoInput = useTemplateRef('photoInput')
const selectedFile = ref<File | null>(null)
const pendingAction = ref<'upload' | 'delete' | null>(null)
const isConfirmingDelete = ref(false)
const uploadError = ref('')
const deleteFailed = ref(false)
const invalidPhoto = 'Выберите файл JPEG или PNG. Изображение должно быть не больше 4096 × 4096 пикселей.'

async function load() {
  releasePhoto()
  photo.value = { status: 'loading' }
  try {
    const result = await getUserPhoto(props.userId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    if (result === 'session-expired') {
      emit('session-expired')
    } else if (result === 'missing') {
      photo.value = { status: 'missing' }
    } else {
      photo.value = { status: 'ready', url: URL.createObjectURL(result) }
    }
  } catch {
    if (!controller.signal.aborted) {
      photo.value = { status: 'error' }
    }
  }
}

function selectPhoto() {
  selectedFile.value = photoInput.value?.files?.[0] ?? null
  uploadError.value = ''
}

async function upload() {
  const file = selectedFile.value
  if (file === null || pendingAction.value !== null || isConfirmingDelete.value || photo.value.status === 'loading') {
    return
  }
  if (file.size === 0 || (file.type !== 'image/jpeg' && file.type !== 'image/png')) {
    uploadError.value = invalidPhoto
    return
  }

  pendingAction.value = 'upload'
  uploadError.value = ''
  try {
    const result = await uploadUserPhoto(props.userId, file, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'saved':
        selectedFile.value = null
        if (photoInput.value) {
          photoInput.value.value = ''
        }
        await load()
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'invalid-photo':
        uploadError.value = invalidPhoto
        break
      case 'too-large':
        uploadError.value = 'Файл превышает допустимый размер.'
    }
  } catch {
    if (!controller.signal.aborted) {
      uploadError.value = 'Не удалось подтвердить загрузку фото. Попробуйте ещё раз.'
    }
  } finally {
    pendingAction.value = null
  }
}

function cancelDelete() {
  isConfirmingDelete.value = false
  deleteFailed.value = false
}

async function remove() {
  if (!isConfirmingDelete.value || photo.value.status !== 'ready' || pendingAction.value !== null) {
    return
  }

  pendingAction.value = 'delete'
  deleteFailed.value = false
  try {
    const result = await deleteUserPhoto(props.userId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    if (result === 'session-expired') {
      emit('session-expired')
      return
    }

    releasePhoto()
    photo.value = { status: 'missing' }
    isConfirmingDelete.value = false
  } catch {
    if (!controller.signal.aborted) {
      deleteFailed.value = true
    }
  } finally {
    pendingAction.value = null
  }
}

function releasePhoto() {
  if (photo.value.status === 'ready') {
    URL.revokeObjectURL(photo.value.url)
  }
}

function showImageError() {
  releasePhoto()
  photo.value = { status: 'error' }
  cancelDelete()
}

onMounted(load)
onUnmounted(() => {
  controller.abort()
  releasePhoto()
})
</script>

<template>
  <div class="profile-photo">
    <div class="photo-preview">
      <img
        v-if="photo.status === 'ready'"
        :src="photo.url"
        alt="Фото профиля"
        width="256"
        height="256"
        @error="showImageError"
      />
      <template v-else>
        <div class="photo-placeholder" aria-hidden="true"></div>
        <p v-if="photo.status === 'loading'" role="status">Загружаем фото…</p>
        <p v-else-if="photo.status === 'missing'">Фото профиля не загружено.</p>
        <div v-else>
          <p role="alert">Не удалось загрузить фото профиля.</p>
          <button type="button" :disabled="pendingAction !== null" @click="load">Повторить загрузку фото</button>
        </div>
      </template>
    </div>
    <form @submit.prevent="upload">
      <label for="profile-photo-file">Новое фото профиля</label>
      <input
        id="profile-photo-file"
        ref="photoInput"
        type="file"
        accept="image/jpeg,image/png"
        :disabled="pendingAction !== null || isConfirmingDelete"
        @change="selectPhoto"
      />
      <button
        type="submit"
        :disabled="selectedFile === null || pendingAction !== null || isConfirmingDelete || photo.status === 'loading'"
      >
        {{ pendingAction === 'upload' ? 'Загружаем…' : 'Загрузить фото' }}
      </button>
      <p v-if="uploadError" role="alert">{{ uploadError }}</p>
    </form>
    <div v-if="photo.status === 'ready'" class="photo-delete" :class="{ 'photo-delete-confirm': isConfirmingDelete }">
      <button
        v-if="!isConfirmingDelete"
        class="delete-trigger"
        type="button"
        :disabled="pendingAction !== null"
        @click="isConfirmingDelete = true"
      >
        Удалить фото
      </button>
      <template v-else>
        <p>Удалить текущее фото профиля?</p>
        <button class="delete-confirm" type="button" :disabled="pendingAction !== null" @click="remove">
          {{ pendingAction === 'delete' ? 'Удаляем…' : 'Подтвердить удаление' }}
        </button>
        <button type="button" :disabled="pendingAction !== null" @click="cancelDelete">Отмена</button>
        <p v-if="deleteFailed" role="alert">Не удалось подтвердить удаление фото. Попробуйте ещё раз.</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.profile-photo {
  display: grid;
  gap: 0.875rem;
  min-width: 0;
  padding: 0.875rem;
  border: 1px solid var(--color-border);
  border-radius: 0.875rem;
  background: #f3f7f5;
}

.photo-preview {
  display: grid;
  justify-items: start;
  gap: 0.5rem;
}

img,
.photo-placeholder {
  display: block;
  width: 6rem;
  max-width: 100%;
  aspect-ratio: 1;
  border-radius: 0.875rem;
}

img {
  height: auto;
  object-fit: cover;
}

.photo-placeholder {
  background:
    radial-gradient(circle at 50% 36%, #aac3b6 15%, transparent 16%),
    radial-gradient(ellipse 42% 42% at 50% 96%, #aac3b6 70%, transparent 72%),
    #e0eee8;
}

p {
  margin: 0;
  color: var(--color-text-muted);
  font-size: 0.875rem;
}

form {
  display: grid;
  justify-items: start;
  gap: 0.5rem;
  min-width: 0;
}

label {
  font-size: 0.875rem;
  font-weight: 600;
}

input {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  padding: 0.25rem;
  border: 1px solid var(--color-control-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  font-size: 0.875rem;
}

input::file-selector-button {
  padding: 0.375rem 0.5rem;
  border: 0;
  border-radius: 0.375rem;
  background: #e2ebe6;
  color: var(--color-accent-strong);
  font: inherit;
  cursor: pointer;
}

button {
  max-width: 100%;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-control-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  color: var(--color-text);
  cursor: pointer;
}

button[type='submit'] {
  border-color: var(--color-accent);
  background: var(--color-accent);
  color: var(--color-on-action);
}

.photo-delete {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.photo-delete-confirm {
  padding: 0.625rem;
  border-radius: 0.625rem;
  background: var(--color-danger-surface);
}

.photo-delete p {
  flex-basis: 100%;
}

.delete-trigger {
  color: var(--color-danger);
}

.delete-confirm {
  border-color: var(--color-danger);
  background: var(--color-danger);
  color: var(--color-on-action);
}

button:disabled {
  border-color: var(--color-border);
  background: var(--color-disabled-surface);
  color: var(--color-text-muted);
  cursor: default;
}

[role='alert'] {
  color: var(--color-danger);
}

:is(input, button):focus-visible {
  outline: 2px solid var(--color-accent);
  outline-offset: 2px;
}

@media (max-width: 760px) {
  .profile-photo {
    padding: 0.75rem;
  }

  .photo-preview {
    justify-items: center;
    text-align: center;
  }

  .photo-delete {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
  }

  button {
    width: 100%;
    min-height: 2.75rem;
  }

  input::file-selector-button {
    min-height: 2.75rem;
  }
}
</style>
