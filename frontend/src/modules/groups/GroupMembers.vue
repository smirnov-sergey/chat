<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import {
  listGroupMembers,
  removeGroupMember,
  transferGroupOwnership,
  type GroupMember,
} from '../../api/conversations'

type MembersState =
  | { status: 'idle' | 'loading' }
  | { status: 'ready'; members: GroupMember[] }
  | { status: 'error'; message: string }

type MemberAction = { member: GroupMember; type: 'remove' | 'transfer' }

const props = defineProps<{ conversationId: number; ownerId: number }>()
const emit = defineEmits<{
  'session-expired': []
  forbidden: [message: string]
  'ownership-transferred': [member: GroupMember]
}>()
const state = ref<MembersState>({ status: 'idle' })
const selection = ref<MemberAction | null>(null)
const isSubmitting = ref(false)
const feedback = ref<{ role: 'status' | 'alert'; message: string } | null>(null)
const controller = new AbortController()

async function load() {
  if (state.value.status === 'loading') {
    return
  }

  state.value = { status: 'loading' }
  chooseAction(null)
  try {
    const result = await listGroupMembers(props.conversationId, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
    } else if (result === 'not-found') {
      state.value = { status: 'error', message: 'Список участников недоступен.' }
    } else {
      state.value = { status: 'ready', members: result }
    }
  } catch {
    if (!controller.signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось загрузить список участников.' }
    }
  }
}

function chooseAction(action: MemberAction | null) {
  selection.value = action
  feedback.value = null
}

async function submitAction() {
  const action = selection.value
  const list = state.value
  if (action === null || action.member.user_id === props.ownerId || list.status !== 'ready' || isSubmitting.value) {
    return
  }

  const { member, type } = action
  isSubmitting.value = true
  feedback.value = null
  try {
    const result = type === 'remove'
      ? await removeGroupMember(props.conversationId, member.user_id, controller.signal)
      : await transferGroupOwnership(props.conversationId, member.user_id, controller.signal)
    if (controller.signal.aborted) {
      return
    }

    switch (result) {
      case 'removed':
        state.value = {
          status: 'ready',
          members: list.members.filter((item) => item.user_id !== member.user_id),
        }
        selection.value = null
        feedback.value = { role: 'status', message: `Участник ${member.username} исключён.` }
        break
      case 'transferred':
        emit('ownership-transferred', member)
        break
      case 'not-found':
        await load()
        break
      case 'session-expired':
        emit('session-expired')
        break
      case 'forbidden':
        emit('forbidden', type === 'remove'
          ? 'Исключать участников может только владелец группы.'
          : 'Передавать владение может только владелец группы.')
        break
      case 'owner-cannot-leave':
        feedback.value = { role: 'alert', message: 'Владельца группы нельзя исключить.' }
    }
  } catch {
    if (!controller.signal.aborted) {
      feedback.value = {
        role: 'alert',
        message: type === 'remove'
          ? 'Не удалось подтвердить исключение. Попробуйте ещё раз.'
          : 'Не удалось подтвердить передачу владения. Попробуйте ещё раз.',
      }
    }
  } finally {
    isSubmitting.value = false
  }
}

onUnmounted(() => controller.abort())
</script>

<template>
  <section class="group-members" aria-labelledby="group-members-title">
    <h3 id="group-members-title">Участники группы</h3>
    <button v-if="state.status === 'idle'" class="button" type="button" @click="load">Показать участников</button>
    <p v-else-if="state.status === 'loading'" role="status">Загружаем участников…</p>
    <template v-else-if="state.status === 'ready'">
      <ul class="group-member-list">
        <li v-for="member in state.members" :key="member.user_id">
          <span class="group-member-name">
            {{ member.username }}<span v-if="member.user_id === ownerId" class="group-member-owner"> (владелец)</span>
          </span>
          <template v-if="member.user_id !== ownerId">
            <div
              v-if="selection?.member.user_id === member.user_id"
              class="group-member-confirm"
              :class="{ 'group-member-confirm-remove': selection.type === 'remove' }"
            >
              <p v-if="selection.type === 'remove'">Исключить {{ member.username }} из группы?</p>
              <p v-else>Передать владение группой пользователю {{ member.username }}? Вы останетесь участником.</p>
              <button
                class="button"
                type="button"
                :class="{ 'button--danger': selection.type === 'remove' }"
                :disabled="isSubmitting"
                @click="submitAction"
              >
                {{ selection.type === 'remove' ? 'Подтвердить исключение' : 'Подтвердить передачу' }}
              </button>
              <button class="button" type="button" :disabled="isSubmitting" @click="chooseAction(null)">Отмена</button>
            </div>
            <template v-else>
              <button
                class="button group-danger-action"
                type="button"
                :aria-label="`Исключить ${member.username}`"
                :disabled="isSubmitting"
                @click="chooseAction({ member, type: 'remove' })"
              >
                Исключить
              </button>
              <button
                class="button"
                type="button"
                :aria-label="`Передать владение пользователю ${member.username}`"
                :disabled="isSubmitting"
                @click="chooseAction({ member, type: 'transfer' })"
              >
                Передать владение
              </button>
            </template>
          </template>
        </li>
      </ul>
      <button class="button" type="button" :disabled="isSubmitting" @click="load">Обновить список</button>
      <p v-if="feedback" :role="feedback.role">{{ feedback.message }}</p>
    </template>
    <template v-else-if="state.status === 'error'">
      <p role="alert">{{ state.message }}</p>
      <button class="button" type="button" @click="load">Повторить</button>
    </template>
  </section>
</template>

<style scoped>
.group-member-list {
  display: grid;
  gap: 0.375rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.group-member-list li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  padding: 0.625rem;
  border: 1px solid #e4ebe7;
  border-radius: 0.625rem;
  background: var(--color-surface);
}

.group-member-name {
  flex: 1 1 8rem;
  min-width: 0;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.group-member-owner {
  color: var(--color-text-muted);
  font-size: 0.8125rem;
  font-weight: 400;
}

.group-member-confirm {
  display: flex;
  flex: 1 1 100%;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.625rem;
  border-radius: 0.5rem;
  background: #edf2ef;
}

.group-member-confirm-remove {
  background: var(--color-danger-surface);
}

.group-member-confirm p {
  flex-basis: 100%;
}

@media (max-width: 760px) {
  .group-member-list li {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.375rem;
  }

  .group-member-name,
  .group-member-confirm {
    grid-column: 1 / -1;
    min-width: 0;
  }

  .group-member-list button {
    width: 100%;
  }

  .group-member-confirm {
    display: grid;
    gap: 0.375rem;
    overflow-wrap: anywhere;
  }
}
</style>
