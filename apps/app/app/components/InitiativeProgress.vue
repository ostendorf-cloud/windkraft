<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The tasks of an approved initiative: done, waiting and running, each a link to the task.
const props = defineProps<{ initiativeId: string }>()
const { t } = useI18n()
const localePath = useLocalePath()

const { query, items } = useInitiativeTasksQuery(() => props.initiativeId)
const status = useViewState(query, () => items.value.length)
const groups = computed(() => groupInitiativeTasks(items.value))
const sections = computed(
  () =>
    [
      { key: 'running', tasks: groups.value.running },
      { key: 'waiting', tasks: groups.value.waiting },
      { key: 'done', tasks: groups.value.done },
    ] as const,
)
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('initiatives.progress.title')">
    <h2 class="text-lg font-semibold">{{ t('initiatives.progress.title') }}</h2>
    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-2">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-12" />
      <UiSkeleton class="h-12" />
    </div>
    <p v-else-if="status === 'error'" role="alert" class="text-destructive">
      {{ t(describeFailure(query.error.value).messageKey) }}
    </p>
    <p v-else-if="status === 'empty'" class="text-muted-foreground">{{ t('initiatives.progress.none') }}</p>
    <template v-else>
      <div v-for="section in sections" :key="section.key" class="flex flex-col gap-2">
        <h3 class="text-sm font-medium text-muted-foreground">
          {{ t(`initiatives.progress.${section.key}`) }} ({{ section.tasks.length }})
        </h3>
        <ul v-if="section.tasks.length > 0" class="flex flex-col gap-2">
          <li v-for="task in section.tasks" :key="task.id">
            <UiItem as-child variant="outline" size="sm">
              <NuxtLink :to="localePath(`/tasks/${task.id}`)">
                <UiItemContent class="min-w-0">
                  <UiItemTitle class="w-full min-w-0 items-start">
                    <span class="shrink-0 tabular-nums text-muted-foreground">#{{ task.number }}</span>
                    <span class="min-w-0 wrap-anywhere">{{ task.title }}</span>
                  </UiItemTitle>
                </UiItemContent>
                <UiItemActions class="shrink-0"><TaskStateBadge :state="task.state" /></UiItemActions>
              </NuxtLink>
            </UiItem>
          </li>
        </ul>
        <p v-else class="text-sm text-muted-foreground">{{ t('initiatives.progress.empty') }}</p>
      </div>
    </template>
  </section>
</template>
