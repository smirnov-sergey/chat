<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import UserAutocomplete from './UserAutocomplete.vue'
import type { UserSearchResult } from '../../api/users'

const props = defineProps<{
  id: string
  label: string
  maxUsers: number
  disabled?: boolean
}>()
const selected = defineModel<UserSearchResult[]>({ required: true })
const emit = defineEmits<{ 'session-expired': [] }>()
const query = ref('')
const excludedUserIds = computed(() => selected.value.map((user) => user.id))
const limitReached = computed(() => selected.value.length >= props.maxUsers)

watch(selected, (users) => {
  if (users.length === 0) {
    query.value = ''
  }
})

function addUser(user: UserSearchResult) {
  query.value = ''
  if (props.disabled || limitReached.value || excludedUserIds.value.includes(user.id)) {
    return
  }
  selected.value = [...selected.value, user]
}

function removeUser(id: number) {
  if (!props.disabled) {
    selected.value = selected.value.filter((user) => user.id !== id)
  }
}
</script>

<template>
  <div class="user-multi-select">
    <UserAutocomplete
      :id="id"
      v-model="query"
      :label="label"
      :disabled="disabled || limitReached"
      :excluded-user-ids="excludedUserIds"
      prevent-form-submit
      @select="addUser"
      @session-expired="emit('session-expired')"
    />
    <ul v-if="selected.length" class="selected-users" aria-label="Выбранные пользователи">
      <li v-for="user in selected" :key="user.id">
        <span class="selected-user-name">{{ user.name }} <small>{{ user.username }}</small></span>
        <button
          class="button"
          type="button"
          :disabled="disabled"
          :aria-label="`Удалить ${user.username}`"
          @click="removeUser(user.id)"
        >×</button>
      </li>
    </ul>
    <small class="field-hint">Выбрано {{ selected.length }} из {{ maxUsers }}</small>
  </div>
</template>

<style scoped>
.user-multi-select {
  display: grid;
  gap: 0.375rem;
  min-width: 0;
}

.selected-users {
  display: grid;
  gap: 0.25rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.selected-users li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  min-width: 0;
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
}

.selected-user-name {
  min-width: 0;
  overflow-wrap: anywhere;
}

.selected-user-name small {
  display: block;
  color: var(--color-text-muted);
}

.selected-users .button {
  flex: none;
  min-width: 2.5rem;
}
</style>
