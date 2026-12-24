<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// An old link to a chat of an earlier release. The task that the chat became has its ID. A chat
// without a task, and an unknown ID, lead to the conversation.
const route = useRoute()
const localePath = useLocalePath()
const id = String(route.params.id)
const query = useTaskQuery(id)

watch(
  [() => query.data.value, () => query.error.value],
  async ([task, error]) => {
    if (task) await navigateTo(localePath(`/tasks/${id}`), { replace: true })
    else if (error) await navigateTo(localePath('/chat'), { replace: true })
  },
  { immediate: true },
)
</script>

<template>
  <UiSkeleton class="mx-auto h-24 w-full max-w-3xl" />
</template>
