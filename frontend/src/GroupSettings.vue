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
  <div v-if="loadFailed">
    <p role="alert">Не удалось загрузить данные группы.</p>
    <button type="button" @click="loadOwner">Повторить</button>
  </div>
  <form v-if="isOwner" aria-labelledby="invite-group-title" @submit.prevent="submit">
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
  <p v-if="error" role="alert">{{ error }}</p>
  <p v-if="processed" role="status">Запрос на приглашение обработан.</p>
  <p v-if="ownershipMessage" role="status">{{ ownershipMessage }}</p>
  <GroupInviteLink
    v-if="isOwner"
    :conversation-id="conversationId"
    @session-expired="emit('session-expired')"
    @forbidden="showOwnerRequired"
  />
  <GroupRenameForm
    v-if="isOwner"
    :conversation-id="conversationId"
    :name="name"
    @renamed="emit('renamed')"
    @session-expired="emit('session-expired')"
    @forbidden="showOwnerRequired('Переименовывать группу может только её владелец.')"
  />
  <GroupMembers
    v-if="isOwner"
    :conversation-id="conversationId"
    :owner-id="currentUserId"
    @session-expired="emit('session-expired')"
    @forbidden="showOwnerRequired"
    @ownership-transferred="updateOwner"
  />
  <GroupLeaveAction
    v-if="groupOwnerId !== null && !isOwner"
    :conversation-id="conversationId"
    :current-user-id="currentUserId"
    @left="emit('left', $event)"
    @session-expired="emit('session-expired')"
  />
</template>

<style scoped>
form {
  display: grid;
  gap: 0.375rem;
  margin-block-start: 1.5rem;
}

textarea {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
}

button {
  justify-self: start;
}
</style>
