<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const taskId = computed(() => String(route.params.id))
useHead({ title: () => t('task.detail.title') })
</script>

<template>
  <div class="flex max-w-3xl flex-col gap-6">
    <BackLink :to="localePath('/tasks')" :label="t('nav.tasks')" />
    <TaskDetail :task-id="taskId" variant="page" />
  </div>
</template>
