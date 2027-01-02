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

const buttonId = (id: string) => `inbox-done-${id}-seen`
const leaveRow = useRowFocus(
  () => items.value.map((item) => item.task.id),
  (id) => document.getElementById(buttonId(id)),
)

async function acknowledge(id: string, button: HTMLElement) {
  if (mutations.acknowledge.isLoading.value) return
  const stay = leaveRow(id, button)
  try {
    await mutations.acknowledge.mutateAsync(id)
  } catch (error) {
    stay()
    notify.failure(error)
  }
}

async function acknowledgeAll(button: HTMLElement) {
  if (mutations.acknowledgeAll.isLoading.value) return
  const stay = leaveRow(null, button)
  try {
    await mutations.acknowledgeAll.mutateAsync()
  } catch (error) {
    stay()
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
    <header class="flex flex-wrap items-end gap-4">
      <h2 id="inbox-done-title" class="text-lg font-semibold">
        {{ t('inbox.done.title', { count: total }) }}
      </h2>
      <PendingButton
        variant="outline"
        size="sm"
        :pending="mutations.acknowledgeAll.isLoading.value"
        @click="acknowledgeAll($event.currentTarget as HTMLElement)"
      >
        {{ t('inbox.done.acknowledgeAll') }}
      </PendingButton>
    </header>
    <ul class="flex flex-col gap-2">
      <li v-for="item in items" :key="item.task.id" class="flex items-center gap-2">
        <div class="min-w-0 flex-1">
          <TaskRow
            :task="item.task"
            :selected="selected === item.task.id"
            :project-name="item.project_name"
            :time="t('inbox.done.doneAt', { time: format.relative(item.done_at) })"
          />
        </div>
        <PendingButton
          :id="buttonId(item.task.id)"
          variant="ghost"
          size="icon"
          :aria-label="t('inbox.done.acknowledge')"
          :title="t('inbox.done.acknowledge')"
          :pending="mutations.acknowledge.isLoading.value"
          @click="acknowledge(item.task.id, $event.currentTarget as HTMLElement)"
        >
          <Check />
        </PendingButton>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </section>
</template>
