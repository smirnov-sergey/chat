<script setup lang="ts">
import { onMounted, onUnmounted, reactive, ref } from 'vue'
import { listNotifications, markNotificationRead, type Notification, type NotificationPage } from './api/notifications'

const emit = defineEmits<{ 'session-expired': [] }>()
const page = ref<NotificationPage | null>(null)
const isLoading = ref(false)
const loadFailed = ref(false)
const readMarks = reactive(new Map<number, 'saving' | 'saved' | 'error'>())
const controller = new AbortController()

const notificationText: Record<Notification['kind'], string> = {
  group_invitation: 'Приглашение в группу',
  group_transfer_ownership: 'Вам передали владение группой',
  user_mention: 'Вас упомянули в сообщении',
}

function formatTime(value: string) {
  return new Date(value).toLocaleString('ru-RU', { dateStyle: 'short', timeStyle: 'short' })
}

function isRead(notification: Notification) {
  return notification.read_at !== null || readMarks.get(notification.id) === 'saved'
}

async function markRead(notification: Notification) {
  const id = notification.id
  if (isRead(notification) || readMarks.get(id) === 'saving') {
    return
  }

  readMarks.set(id, 'saving')
  try {
    const result = await markNotificationRead(id, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      readMarks.delete(id)
      emit('session-expired')
      return
    }

    readMarks.set(id, 'saved')
  } catch {
    if (!controller.signal.aborted) {
      readMarks.set(id, 'error')
    }
  }
}

async function load() {
  const current = page.value
  if (isLoading.value || current?.next_cursor === null) {
    return
  }

  isLoading.value = true
  loadFailed.value = false
  try {
    const result = await listNotifications(controller.signal, current?.next_cursor)
    if (controller.signal.aborted) {
      return
    }
    if (result === null) {
      emit('session-expired')
      return
    }

    page.value = {
      notifications: [...(current?.notifications ?? []), ...result.notifications],
      next_cursor: result.next_cursor,
    }
  } catch {
    if (!controller.signal.aborted) {
      loadFailed.value = true
    }
  } finally {
    isLoading.value = false
  }
}

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section id="notification-list" aria-labelledby="notification-list-title">
    <h2 id="notification-list-title">Уведомления</h2>
    <template v-if="page">
      <ul v-if="page.notifications.length">
        <li v-for="notification in page.notifications" :key="notification.id">
          {{ notificationText[notification.kind] }}
          <time :datetime="notification.created_at">{{ formatTime(notification.created_at) }}</time>
          <span v-if="isRead(notification)">Прочитано</span>
          <button
            v-else
            type="button"
            :disabled="readMarks.get(notification.id) === 'saving'"
            @click="markRead(notification)"
          >
            {{ readMarks.get(notification.id) === 'saving' ? 'Отмечаем…' : 'Отметить прочитанным' }}
          </button>
          <p v-if="readMarks.get(notification.id) === 'error'" role="alert">
            Не удалось отметить уведомление прочитанным. Попробуйте ещё раз.
          </p>
        </li>
      </ul>
      <p v-else role="status">У вас пока нет уведомлений.</p>
    </template>
    <p v-if="isLoading" role="status">Загружаем уведомления…</p>
    <p v-if="loadFailed" role="alert">Не удалось загрузить уведомления.</p>
    <button v-if="loadFailed || page?.next_cursor" type="button" :disabled="isLoading" @click="load">
      {{ loadFailed ? 'Повторить' : 'Загрузить ещё' }}
    </button>
  </section>
</template>

<style scoped>
time {
  display: block;
  color: #475569;
  font-size: 0.875rem;
}

li + li {
  margin-block-start: 0.5rem;
}
</style>
