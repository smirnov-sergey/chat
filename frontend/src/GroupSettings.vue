<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import GroupInviteLink from './GroupInviteLink.vue'
import GroupLeaveAction from './GroupLeaveAction.vue'
import GroupMembers from './GroupMembers.vue'
import GroupRenameForm from './GroupRenameForm.vue'
import { getGroupOwnerId, inviteGroupUsers, type GroupMember } from './api/conversations'
import { parseInviteeUsernames } from './groupInvitees'

const props = defineProps<{ conversationId: number; currentUserId: number; name: string }>()
const emit = defineEmits<{ 'session-expired': []; renamed: []; left: [conversationId: number] }>()
const controller = new AbortController()
const groupOwnerId = ref<number | null>(null)
const isOwner = computed(() => groupOwnerId.value === props.currentUserId)
const loadFailed = ref(false)
const isSubmitting = ref(false)
const input = ref('')
const error = ref('')
const processed = ref(false)
const ownershipMessage = ref('')

const invitationErrors = {
  forbidden: 'Приглашать пользователей может только владелец группы.',
  'not-found': 'Проверьте имена пользователей и доступ к группе.',
  invalid: 'Проверьте имена пользователей. Укажите от 1 до 50 имён.',
}

function showOwnerRequired(message = invitationErrors.forbidden) {
  error.value = message
  groupOwnerId.value = null
}

function updateOwner(member: GroupMember) {
  groupOwnerId.value = member.user_id
  processed.value = false
  error.value = ''
  ownershipMessage.value = `Новый владелец группы — ${member.username}.`
}

async function loadOwner() {
  loadFailed.value = false
  try {
    const ownerId = await getGroupOwnerId(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (ownerId === null) {
      emit('session-expired')
      return
    }
    groupOwnerId.value = ownerId
  } catch {
    if (!controller.signal.aborted) {
      loadFailed.value = true
    }
  }
}

async function submit() {
  if (!isOwner.value || isSubmitting.value) {
    return
  }

  error.value = ''
  processed.value = false
  const usernames = parseInviteeUsernames(input.value)
  if (usernames.length < 1 || usernames.length > 50) {
    error.value = 'Укажите от 1 до 50 имён пользователей.'
    return
  }

  isSubmitting.value = true
  try {
    const result = await inviteGroupUsers(props.conversationId, usernames, controller.signal)
    if (controller.signal.aborted || !isOwner.value) {
      return
    }
    if (result === 'session-expired') {
      emit('session-expired')
      return
    }
    if (result === 'processed') {
      input.value = ''
      processed.value = true
    } else {
      if (result === 'forbidden') {
        showOwnerRequired()
      } else {
        error.value = invitationErrors[result]
      }
    }
  } catch {
    if (!controller.signal.aborted && isOwner.value) {
      error.value = 'Не удалось обработать приглашения. Попробуйте ещё раз.'
    }
  } finally {
    isSubmitting.value = false
  }
}

onMounted(loadOwner)
onUnmounted(() => controller.abort())
</script>

<template>
  <section
    v-if="groupOwnerId !== null || loadFailed || error"
    class="group-settings"
    aria-labelledby="group-settings-title"
  >
    <h2 id="group-settings-title">Настройки группы</h2>
    <div class="group-settings-body">
      <div v-if="loadFailed" class="group-settings-card">
        <p role="alert">Не удалось загрузить данные группы.</p>
        <button type="button" @click="loadOwner">Повторить</button>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <p v-if="processed" role="status">Запрос на приглашение обработан.</p>
      <p v-if="ownershipMessage" role="status">{{ ownershipMessage }}</p>
      <div v-if="isOwner" class="group-settings-grid">
        <form class="group-settings-card" aria-labelledby="invite-group-title" @submit.prevent="submit">
          <h3 id="invite-group-title">Пригласить в группу</h3>
          <label for="existing-group-invitees">Имена пользователей</label>
          <textarea
            id="existing-group-invitees"
            v-model="input"
            aria-describedby="existing-group-invitees-hint"
            :disabled="isSubmitting"
            required
          ></textarea>
          <small id="existing-group-invitees-hint">От 1 до 50 имён через запятую или по одному на строку.</small>
          <button type="submit" :disabled="isSubmitting">Пригласить</button>
        </form>
        <GroupInviteLink
          class="group-settings-card"
          :conversation-id="conversationId"
          @session-expired="emit('session-expired')"
          @forbidden="showOwnerRequired"
        />
        <GroupRenameForm
          class="group-settings-card"
          :conversation-id="conversationId"
          :name="name"
          @renamed="emit('renamed')"
          @session-expired="emit('session-expired')"
          @forbidden="showOwnerRequired('Переименовывать группу может только её владелец.')"
        />
        <GroupMembers
          class="group-settings-card group-settings-members"
          :conversation-id="conversationId"
          :owner-id="currentUserId"
          @session-expired="emit('session-expired')"
          @forbidden="showOwnerRequired"
          @ownership-transferred="updateOwner"
        />
      </div>
      <GroupLeaveAction
        v-else-if="groupOwnerId !== null"
        :conversation-id="conversationId"
        :current-user-id="currentUserId"
        @left="emit('left', $event)"
        @session-expired="emit('session-expired')"
      />
    </div>
  </section>
</template>

<style scoped>
.group-settings {
  margin-block-start: 1rem;
  border: 1px solid var(--color-border);
  border-radius: 1rem;
  background: var(--color-surface);
  color: var(--color-text);
}

h2 {
  margin: 0;
  padding: 1rem 1.25rem;
  border-block-end: 1px solid var(--color-border);
  font-size: 1.125rem;
}

.group-settings-body {
  padding: 0.875rem;
}

.group-settings-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 15rem), 1fr));
  gap: 0.75rem;
}

.group-settings-card {
  display: grid;
  align-content: start;
  gap: 0.5rem;
  min-width: 0;
  padding: 0.875rem;
  border: 1px solid #e4ebe7;
  border-radius: 0.75rem;
  background: #f3f7f5;
}

.group-settings-members {
  grid-column: 1 / -1;
}

.group-settings :deep(h3) {
  margin: 0;
  font-size: 0.9375rem;
}

.group-settings :deep(p) {
  margin: 0;
}

.group-settings-body > p {
  margin-block-end: 0.75rem;
}

.group-settings :deep(label),
.group-settings :deep(small) {
  color: var(--color-text-muted);
  font-size: 0.875rem;
}

.group-settings :deep(:is(input, textarea)) {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  padding: 0.5rem 0.625rem;
  border: 1px solid var(--color-control-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  color: var(--color-text);
}

.group-settings :deep(textarea) {
  min-height: 3.5rem;
  resize: vertical;
}

.group-settings :deep(button) {
  justify-self: start;
  max-width: 100%;
  padding: 0.5rem 0.625rem;
  border: 1px solid var(--color-control-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
  color: var(--color-accent-strong);
  cursor: pointer;
}

.group-settings :deep(button[type='submit']) {
  border-color: var(--color-accent);
  background: var(--color-accent);
  color: var(--color-on-action);
}

.group-settings :deep(.group-danger-action),
.group-settings :deep([role='alert']) {
  color: var(--color-danger);
}

.group-settings :deep(.group-danger-confirm) {
  border-color: var(--color-danger);
  background: var(--color-danger);
  color: var(--color-on-action);
}

.group-settings :deep(button:disabled) {
  border-color: var(--color-border);
  background: var(--color-disabled-surface);
  color: var(--color-text-muted);
  cursor: default;
}

.group-settings :deep(:is(button, input, textarea):focus-visible) {
  outline: 2px solid var(--color-accent);
  outline-offset: 2px;
}

@media (max-width: 760px) {
  h2 {
    padding: 0.75rem 0.875rem;
  }

  .group-settings-body,
  .group-settings-card {
    padding: 0.625rem;
  }

  .group-settings-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .group-settings :deep(:is(button, input)) {
    box-sizing: border-box;
    min-height: 2.75rem;
  }

  .group-settings :deep(form button[type='submit']) {
    width: 100%;
  }
}
</style>
