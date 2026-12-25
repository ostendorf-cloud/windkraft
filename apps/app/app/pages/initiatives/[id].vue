<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'

// An old link to a chat of an earlier release. The task that the chat became has its ID. A chat
// without a task, and an unknown ID, lead to the conversation. When the server does not say whether
// the task exists, the page offers to ask again.
const route = useRoute()
const localePath = useLocalePath()
const id = String(route.params.id)
const query = useTaskQuery(id)
// 400 is an ID that is no UUID.
const failed = computed(
  () =>
    !!query.error.value &&
    !(query.error.value instanceof ApiError && [400, 404].includes(query.error.value.status)),
)

watch(
  [() => query.data.value, () => query.error.value],
  async ([task, error]) => {
    if (task) await navigateTo(localePath(`/tasks/${id}`), { replace: true })
    else if (error && !failed.value) await navigateTo(localePath('/chat'), { replace: true })
  },
  { immediate: true },
)
</script>

<template>
  <div class="w-full max-w-3xl">
    <LoadError v-if="failed" :error="query.error.value" @retry="query.refetch()" />
    <LoadingSkeleton v-else shape="detail" />
  </div>
</template>
