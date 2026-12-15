<script setup lang="ts">
import { onMounted, ref } from 'vue'
import LoginForm from './LoginForm.vue'
import { getHealth } from './api/health'

const status = ref<'loading' | 'ok' | 'error'>('loading')
const statusText = {
  loading: 'Проверяем ответ сервера…',
  ok: 'Сервер отвечает: ok',
  error: 'Не удалось получить статус сервера',
}

onMounted(async () => {
  try {
    status.value = await getHealth()
  } catch {
    status.value = 'error'
  }
})
</script>

<template>
  <main>
    <h1>Chat</h1>
    <p role="status">{{ statusText[status] }}</p>
    <LoginForm />
  </main>
</template>
