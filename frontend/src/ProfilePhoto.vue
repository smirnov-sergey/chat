<script setup lang="ts">
import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue'
import { getUserPhoto, uploadUserPhoto } from './api/profile'

type PhotoState =
  | { status: 'loading' | 'missing' | 'error' }
  | { status: 'ready'; url: string }

const props = defineProps<{ userId: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const controller = new AbortController()
const photo = ref<PhotoState>({ status: 'loading' })
const photoInput = useTemplateRef('photoInput')
const selectedFile = ref<File | null>(null)
const isUploading = ref(false)
const uploadError = ref('')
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
  if (file === null || isUploading.value || photo.value.status === 'loading') {
    return
  }
  if (file.size === 0 || (file.type !== 'image/jpeg' && file.type !== 'image/png')) {
    uploadError.value = invalidPhoto
    return
  }

  isUploading.value = true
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
    isUploading.value = false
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
}

onMounted(load)
onUnmounted(() => {
  controller.abort()
  releasePhoto()
})
</script>

<template>
  <img
    v-if="photo.status === 'ready'"
    :src="photo.url"
    alt="Фото профиля"
    width="256"
    height="256"
    @error="showImageError"
  />
  <p v-else-if="photo.status === 'loading'" role="status">Загружаем фото…</p>
  <p v-else-if="photo.status === 'missing'">Фото профиля не загружено.</p>
  <div v-else>
    <p role="alert">Не удалось загрузить фото профиля.</p>
    <button type="button" :disabled="isUploading" @click="load">Повторить загрузку фото</button>
  </div>
  <form @submit.prevent="upload">
    <label for="profile-photo-file">Новое фото профиля</label>
    <input
      id="profile-photo-file"
      ref="photoInput"
      type="file"
      accept="image/jpeg,image/png"
      :disabled="isUploading"
      @change="selectPhoto"
    />
    <button type="submit" :disabled="selectedFile === null || isUploading || photo.status === 'loading'">
      {{ isUploading ? 'Загружаем…' : 'Загрузить фото' }}
    </button>
    <p v-if="uploadError" role="alert">{{ uploadError }}</p>
  </form>
</template>

<style scoped>
img {
  display: block;
  width: 8rem;
  max-width: 100%;
  height: auto;
  border-radius: 0.5rem;
}

form {
  display: grid;
  justify-items: start;
  gap: 0.375rem;
  margin-block-start: 1rem;
}

input {
  max-width: 100%;
}
</style>
