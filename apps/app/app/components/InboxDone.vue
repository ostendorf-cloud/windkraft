<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Check } from '@lucide/vue'

// The finished tasks nobody marked as seen. The section stays hidden until one is there.
// A row is a link, so the button to mark it sits next to it.
defineProps<{ selected: string | null }>()

const { t } = useI18n()
const notify = useNotify()
const format = useFormat()
const mutations = useTaskMutations()
const { query, items, total } = useInboxDoneQuery()
const failed = computed(() => !!query.error.value && items.value.length === 0)

async function acknowledge(id: string) {
  try {
    await mutations.acknowledge.mutateAsync(id)
  } catch (error) {
    notify.failure(error)
  }
}

async function acknowledgeAll() {
  try {
    await mutations.acknowledgeAll.mutateAsync()
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <LoadError
    v-if="failed"
    :error="query.error.value"
    :title="t('inbox.done.failed')"
    @retry="query.refetch()"
  />
  <section v-else-if="total > 0" class="flex flex-col gap-4" aria-labelledby="inbox-done-title">
    <header class="flex flex-wrap items-end justify-between gap-4">
      <h2 id="inbox-done-title" class="text-lg font-semibold">
        {{ t('inbox.done.title', { count: total }) }}
      </h2>
      <UiButton
        variant="outline"
        size="sm"
        :disabled="mutations.acknowledgeAll.isLoading.value"
        @click="acknowledgeAll"
      >
        {{ t('inbox.done.acknowledgeAll') }}
      </UiButton>
    </header>
    <ul class="flex flex-col gap-2">
      <li v-for="item in items" :key="item.task.id" class="flex items-center gap-2">
        <div class="min-w-0 flex-1">
          <TaskRow
            :task="item.task"
            :selected="selected === item.task.id"
            :project-name="item.project_name"
            :note="t('inbox.done.doneAt', { time: format.relative(item.done_at) })"
          />
        </div>
        <UiButton
          variant="ghost"
          size="icon"
          :aria-label="t('inbox.done.acknowledge')"
          :title="t('inbox.done.acknowledge')"
          :disabled="mutations.acknowledge.isLoading.value"
          @click="acknowledge(item.task.id)"
        >
          <Check />
        </UiButton>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </section>
</template>
