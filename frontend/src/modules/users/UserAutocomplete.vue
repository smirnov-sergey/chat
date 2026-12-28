<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { searchUsers, type UserSearchResult } from '../../api/users'

type SearchState =
  | { status: 'idle' | 'loading' }
  | { status: 'ready'; users: UserSearchResult[] }
  | { status: 'error'; message: string }

const props = defineProps<{
  id: string
  label: string
  name?: string
  disabled?: boolean
  required?: boolean
  excludedUserIds?: number[]
  preventFormSubmit?: boolean
}>()
const model = defineModel<string>({ required: true })
const emit = defineEmits<{ 'session-expired': []; select: [user: UserSearchResult] }>()
const searchActive = ref(false)
const state = ref<SearchState>({ status: 'idle' })
const activeIndex = ref(-1)
const resultsList = useTemplateRef<HTMLUListElement>('resultsList')
const availableUsers = computed(() => state.value.status === 'ready'
  ? state.value.users.filter((user) => !props.excludedUserIds?.includes(user.id))
  : [])
const activeUser = computed(() => availableUsers.value[activeIndex.value])
const searchDelayMs = 300

watch(availableUsers, () => { activeIndex.value = -1 })

watch([() => model.value.trim().toLowerCase(), searchActive, () => props.disabled], ([query, isActive, disabled], _, onCleanup) => {
  state.value = { status: 'idle' }
  activeIndex.value = -1
  if (!isActive || disabled || !/^[a-z0-9_]{3,32}$/.test(query)) {
    return
  }

  const request = new AbortController()
  const timer = setTimeout(() => void search(query, request.signal), searchDelayMs)
  onCleanup(() => {
    clearTimeout(timer)
    request.abort()
  })
})

async function search(query: string, signal: AbortSignal) {
  state.value = { status: 'loading' }
  try {
    const result = await searchUsers(query, signal)
    if (signal.aborted) {
      return
    }
    if (result === 'session-expired') {
      state.value = { status: 'idle' }
      emit('session-expired')
    } else if (result === 'invalid-query') {
      state.value = { status: 'error', message: 'Проверьте имя пользователя.' }
    } else {
      state.value = { status: 'ready', users: result }
    }
  } catch {
    if (!signal.aborted) {
      state.value = { status: 'error', message: 'Не удалось найти пользователей.' }
    }
  }
}

function closeSearch() {
  searchActive.value = false
  state.value = { status: 'idle' }
  activeIndex.value = -1
}

function selectUser(user: UserSearchResult) {
  closeSearch()
  model.value = user.username
  emit('select', user)
}

function handleKeydown(event: KeyboardEvent) {
  if (event.isComposing) {
    return
  }
  if (event.key === 'Escape' && searchActive.value) {
    event.preventDefault()
    event.stopPropagation()
    closeSearch()
    return
  }
  if (event.key === 'Enter' && props.preventFormSubmit) {
    event.preventDefault()
  }
  if (availableUsers.value.length === 0) {
    return
  }

  const lastIndex = availableUsers.value.length - 1
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    if (event.key === 'ArrowDown') {
      activeIndex.value = Math.min(activeIndex.value + 1, lastIndex)
    } else {
      activeIndex.value = activeIndex.value < 0 ? lastIndex : Math.max(activeIndex.value - 1, 0)
    }
    void nextTick(() => resultsList.value?.children[activeIndex.value]?.scrollIntoView?.({ block: 'nearest' }))
  } else if (event.key === 'Enter' && activeUser.value) {
    event.preventDefault()
    event.stopPropagation()
    selectUser(activeUser.value)
  }
}
</script>

<template>
  <div class="user-autocomplete">
    <label class="field-label" :for="id">{{ label }}</label>
    <input
      :id="id"
      v-model="model"
      :name="name"
      class="field"
      autocomplete="off"
      autocapitalize="none"
      :spellcheck="false"
      :disabled="disabled"
      :required="required"
      role="combobox"
      aria-autocomplete="list"
      :aria-expanded="availableUsers.length > 0"
      :aria-controls="availableUsers.length > 0 ? `${id}-results` : undefined"
      :aria-activedescendant="activeUser ? `${id}-result-${activeUser.id}` : undefined"
      @focus="searchActive = true"
      @input="searchActive = true"
      @blur="closeSearch"
      @keydown="handleKeydown"
    />
    <div v-if="state.status !== 'idle'" class="user-search-panel">
      <p v-if="state.status === 'loading'" role="status">Ищем пользователей…</p>
      <p v-else-if="state.status === 'error'" role="alert">{{ state.message }}</p>
      <template v-else-if="state.status === 'ready'">
        <p v-if="availableUsers.length === 0" role="status">Пользователи не найдены.</p>
        <ul v-else :id="`${id}-results`" ref="resultsList" class="user-search-results" role="listbox" :aria-label="label">
          <li
            v-for="(user, index) in availableUsers"
            :id="`${id}-result-${user.id}`"
            :key="user.id"
            class="user-search-result"
            role="option"
            :aria-selected="activeIndex === index"
            @mousedown.prevent
            @click="selectUser(user)"
          >
            <span class="user-search-name">{{ user.name }}</span>
            <span class="user-search-username">{{ user.username }}</span>
          </li>
        </ul>
      </template>
    </div>
  </div>
</template>

<style scoped>
.user-autocomplete {
  display: grid;
  gap: 0.375rem;
  min-width: 0;
}

.user-search-panel {
  min-width: 0;
  max-height: 16rem;
  overflow: auto;
  border: 1px solid var(--color-border);
  border-radius: 0.625rem;
  background: var(--color-surface);
}

.user-search-panel p {
  margin: 0;
  padding: 0.625rem 0.75rem;
  font-size: 0.875rem;
  color: var(--color-text-muted);
}

.user-search-panel [role='alert'] {
  color: var(--color-danger);
}

.user-search-results {
  margin: 0;
  padding: 0;
  list-style: none;
}

.user-search-result {
  display: grid;
  gap: 0.125rem;
  padding: 0.5rem 0.75rem;
  overflow-wrap: anywhere;
  cursor: pointer;
}

.user-search-result:hover,
.user-search-result[aria-selected='true'] {
  background: #edf2ef;
}

.user-search-result + .user-search-result {
  border-top: 1px solid var(--color-border);
}

.user-search-name {
  font-weight: 600;
}

.user-search-username {
  color: var(--color-text-muted);
  font-size: 0.875rem;
}
</style>
