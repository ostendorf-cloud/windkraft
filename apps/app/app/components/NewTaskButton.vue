<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'

// The button that opens "New task". It shows the key that opens it from anywhere.
// `plain` leaves the key out of sight, a screen reader still hears it.
defineProps<{ plain?: boolean }>()
const { t } = useI18n()
const createTask = useCreateTask()
</script>

<template>
  <UiButton @click="createTask.show()">
    <Plus />
    {{ t('task.create.button') }}
    <UiKbd v-if="!plain" aria-hidden="true">{{ createTaskKey.toUpperCase() }}</UiKbd>
    <span class="sr-only">{{ t('task.create.shortcut', { key: createTaskKey.toUpperCase() }) }}</span>
  </UiButton>
</template>
