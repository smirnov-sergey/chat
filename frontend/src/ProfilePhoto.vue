<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { getUserPhoto } from './api/profile'

type PhotoState =
  | { status: 'loading' | 'missing' | 'error' }
  | { status: 'ready'; url: string }

const props = defineProps<{ userId: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const controller = new AbortController()
const photo = ref<PhotoState>({ status: 'loading' })

async function load() {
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
    <button type="button" @click="load">Повторить загрузку фото</button>
  </div>
</template>

<style scoped>
img {
  display: block;
  width: 8rem;
  max-width: 100%;
  height: auto;
  border-radius: 0.5rem;
}
</style>
