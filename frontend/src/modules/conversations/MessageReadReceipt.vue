<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ read: boolean }>()
const label = computed(() => props.read ? 'Прочитано' : 'Отправлено')
</script>

<template>
  <span
    class="message-read-receipt"
    :class="{ 'message-read-receipt--read': read }"
    role="img"
    :aria-label="label"
    :title="label"
  >{{ read ? '✓✓' : '✓' }}</span>
</template>

<style scoped>
.message-read-receipt {
  display: inline-block;
  inline-size: 2em;
  color: var(--color-text-muted);
  font-size: 0.75rem;
  text-align: end;
  white-space: nowrap;
}

.message-read-receipt--read {
  color: var(--color-accent-strong);
}
</style>
