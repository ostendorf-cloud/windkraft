<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const taskId = computed(() => String(route.params.id))
useHead({ title: () => t('task.detail.title') })
</script>

<template>
  <div class="mx-auto flex max-w-3xl flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath('/tasks')">
          <ArrowLeft />
          {{ t('nav.tasks') }}
        </NuxtLink>
      </UiButton>
    </div>
    <TaskDetail :task-id="taskId" variant="page" />
  </div>
</template>
