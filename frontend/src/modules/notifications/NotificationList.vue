<script setup lang="ts">
import { onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { listNotifications, markNotificationRead, type Notification, type NotificationPage } from '../../api/notifications'

const props = defineProps<{ revision?: number }>()
const emit = defineEmits<{ 'session-expired': [] }>()
const page = ref<NotificationPage | null>(null)
const isLoading = ref(false)
const loadFailed = ref(false)
const readMarks = reactive(new Map<number, 'saving' | 'saved' | 'error'>())
const controller = new AbortController()
let loadedPages = 0
let refreshRequested = false
let retryRefresh = false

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
  const refreshing = refreshRequested || retryRefresh
  if (isLoading.value || (!refreshing && page.value?.next_cursor === null)) {
    return
  }

  refreshRequested = false
  isLoading.value = true
  loadFailed.value = false
  try {
    let current: NotificationPage | null = refreshing ? null : page.value
    let fetchedPages = 0
    const pagesToLoad = refreshing ? Math.max(loadedPages, 1) : 1
    do {
      const result = await listNotifications(controller.signal, current?.next_cursor ?? undefined)
      if (controller.signal.aborted) {
        return
      }
      if (result === null) {
        refreshRequested = false
        emit('session-expired')
        return
      }

      current = {
        notifications: [...(current?.notifications ?? []), ...result.notifications],
        next_cursor: result.next_cursor,
      }
      fetchedPages++
    } while (fetchedPages < pagesToLoad && current.next_cursor !== null)

    page.value = current
    loadedPages = refreshing ? fetchedPages : loadedPages + fetchedPages
    retryRefresh = false
  } catch {
    if (!controller.signal.aborted) {
      retryRefresh = refreshing
      loadFailed.value = true
    }
  } finally {
    isLoading.value = false
    if (refreshRequested && !controller.signal.aborted) {
      void load()
    }
  }
}

watch(() => props.revision, () => {
  refreshRequested = true
  void load()
})
onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section id="notification-list" class="notification-panel" aria-labelledby="notification-list-title">
    <h2 id="notification-list-title">Уведомления</h2>
    <template v-if="page">
      <ul v-if="page.notifications.length" class="notification-items">
        <li
          v-for="notification in page.notifications"
          :key="notification.id"
          class="notification-item"
          :class="{ 'notification-unread': !isRead(notification) }"
        >
          <div class="notification-details">
            <p class="notification-title">{{ notificationText[notification.kind] }}</p>
            <div class="notification-meta">
              <time :datetime="notification.created_at">{{ formatTime(notification.created_at) }}</time>
              <span class="notification-state">
                {{ isRead(notification) ? 'Прочитано' : 'Непрочитано' }}
              </span>
            </div>
          </div>
          <button
            v-if="!isRead(notification)"
            class="button"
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
      <p v-else class="notification-feedback" role="status">У вас пока нет уведомлений.</p>
    </template>
    <p v-if="isLoading" class="notification-feedback" role="status">Загружаем уведомления…</p>
    <p v-if="loadFailed" class="notification-feedback" role="alert">Не удалось загрузить уведомления.</p>
    <button
      v-if="loadFailed || page?.next_cursor"
      class="button notification-more"
      type="button"
      :disabled="isLoading"
      @click="load"
    >
      {{ loadFailed ? 'Повторить' : 'Загрузить ещё' }}
    </button>
  </section>
</template>

<style scoped>
.notification-panel {
  margin-block: 0.75rem 1rem;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: var(--color-surface);
  color: var(--color-text);
}

.notification-panel h2 {
  margin: 0;
  padding: 1rem 1.25rem;
  border-block-end: 1px solid var(--color-border);
  font-size: 1.125rem;
}

.notification-items {
  display: grid;
  gap: 0.375rem;
  margin: 0;
  padding: 0.75rem;
  list-style: none;
}

.notification-item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
  padding: 0.75rem 0.875rem;
  border: 1px solid #e4ebe7;
  border-radius: 0.625rem;
}

.notification-unread {
  border-color: #b6d2c3;
  border-inline-start: 0.25rem solid var(--color-accent);
  background: #edf5f0;
}

.notification-details {
  flex: 1 1 15rem;
  min-width: 0;
}

.notification-title {
  margin: 0 0 0.25rem;
  overflow-wrap: anywhere;
  font-weight: 600;
}

.notification-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25rem 0.5rem;
  color: var(--color-text-muted);
  font-size: 0.8125rem;
}

.notification-state {
  padding-inline: 0.5rem;
  border-radius: 0.75rem;
  background: #edf2ef;
}

.notification-unread .notification-state {
  background: #d7ecdf;
  color: var(--color-accent-strong);
}

.notification-feedback {
  margin: 0;
  padding: 0.75rem 1.25rem;
  color: var(--color-text-muted);
}

.notification-item [role='alert'] {
  flex-basis: 100%;
  margin: 0;
  font-size: 0.875rem;
}

.notification-panel [role='alert'] {
  color: var(--color-danger);
}

.notification-more {
  margin: 0 0.75rem 0.75rem;
}

@media (max-width: 760px) {
  .notification-panel h2 {
    padding: 0.875rem 0.75rem;
  }

  .notification-feedback {
    padding-inline: 0.75rem;
  }

  .notification-item {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    padding-inline: 0.75rem;
  }

  .notification-more {
    width: calc(100% - 1.5rem);
  }
}
</style>
