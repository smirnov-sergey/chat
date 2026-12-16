<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { renameGroup } from './api/conversations'

const props = defineProps<{ conversationId: number; name: string }>()
const emit = defineEmits<{ renamed: []; 'session-expired': []; forbidden: [] }>()
const controller = new AbortController()
const name = ref(props.name)
const isSaving = ref(false)
const feedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)

watch(() => props.name, (current, previous) => {
  if (name.value === previous && !isSaving.value) {
    name.value = current
  }
})

async function save() {
  if (isSaving.value || name.value === props.name) {
    return
  }

  isSaving.value = true
  feedback.value = null
  try {
    const result = await renameGroup(props.conversationId, name.value, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result.status) {
      case 'renamed':
        name.value = result.name
        feedback.value = { role: 'status', message: 'Название группы сохранено.' }
        emit('renamed')
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        emit('forbidden')
        break
      case 'invalid-name':
        feedback.value = { role: 'alert', message: 'Укажите название от 1 до 100 символов.' }
        break
      case 'not-found':
        feedback.value = { role: 'alert', message: 'Группа недоступна.' }
    }
  } catch {
    if (!controller.signal.aborted) {
      feedback.value = { role: 'alert', message: 'Не удалось сохранить название. Попробуйте ещё раз.' }
    }
  } finally {
    isSaving.value = false
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <form aria-labelledby="rename-group-title" @submit.prevent="save">
    <h3 id="rename-group-title">Переименовать группу</h3>
    <label for="rename-group-name">Название группы</label>
    <input id="rename-group-name" v-model="name" :disabled="isSaving" required @input="feedback = null" />
    <button type="submit" :disabled="isSaving || name === props.name">Сохранить название</button>
    <p v-if="feedback" :role="feedback.role">{{ feedback.message }}</p>
  </form>
</template>

<style scoped>
form {
  display: grid;
  gap: 0.375rem;
  margin-block-start: 1.5rem;
}

input {
  min-width: 0;
}

button {
  justify-self: start;
}
</style>
