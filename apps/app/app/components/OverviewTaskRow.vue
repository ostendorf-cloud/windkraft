<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight, KeyRound, Navigation } from '@lucide/vue'
import type { RouteLocationRaw } from 'vue-router'

// One task of the overview: the mark of its project, title, one line below, its place in the workflow and a
// time. The whole row is the link that opens the panel. On a narrow page the parts stand below each other.
const props = defineProps<{
  id: string
  to: RouteLocationRaw
  title: string
  project?: string | null
  /** Instead of the mark of a project, for an item that has none. */
  icon?: 'proposal' | 'secret'
  /** What the person does, in front of the line below the title. */
  action?: string
  line?: string | null
  /** The task whose workflow has the step, or `null` for an item without one. */
  taskId?: string | null
  stepKey?: string | null
  time?: string
  selected: boolean
}>()

// The workflow revision of the task names its steps. The list of tasks does not hold it.
const task = useTaskQuery(() => (props.stepKey ? (props.taskId ?? null) : null))
const workflow = useWorkflowRevisionQuery(() => (props.stepKey ? task.data.value : undefined))
const place = computed(() => stepPlace(workflow.data.value?.steps, props.stepKey))
</script>

<template>
  <NuxtLink
    :to="to"
    :data-item="id"
    :aria-current="selected ? 'true' : undefined"
    class="grid grid-cols-[2.25rem_minmax(0,1fr)_0.875rem] items-start gap-x-4 gap-y-3 px-4 py-3.5 outline-none hover:bg-accent/50 focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset aria-[current=true]:bg-primary/15 @2xl/rows:grid-cols-[2.25rem_minmax(0,1fr)_12.25rem_5.5rem_0.875rem] @2xl/rows:items-center"
  >
    <span
      v-if="icon"
      class="inline-flex size-9 items-center justify-center rounded-lg bg-primary/15 text-primary"
      aria-hidden="true"
    >
      <Navigation v-if="icon === 'proposal'" class="size-4" />
      <KeyRound v-else class="size-4" />
    </span>
    <EntityMark v-else :project="project ?? title" />
    <div class="min-w-0">
      <p class="text-[15px] leading-snug font-semibold wrap-anywhere">{{ title }}</p>
      <p v-if="action || line" class="mt-0.5 text-[13.5px] wrap-anywhere text-muted-foreground">
        <span v-if="action" class="text-(--pace-soon)">{{ action }}</span><template v-if="action && line">
          · </template
        >{{ line }}
      </p>
    </div>
    <ChevronRight
      class="size-3.5 text-muted-foreground @max-2xl/rows:col-start-3 @max-2xl/rows:row-start-1 @max-2xl/rows:mt-1 @2xl/rows:order-last"
      aria-hidden="true"
    />
    <div class="min-w-0 @max-2xl/rows:col-start-2 @max-2xl/rows:empty:hidden">
      <StepProgress v-if="place" :name="place.name" :index="place.index" :total="place.total" />
      <StepProgress v-else-if="stepKey" :name="humanizeKey(stepKey)" />
    </div>
    <p
      class="text-[13px] text-muted-foreground tabular-nums @max-2xl/rows:col-start-2 @max-2xl/rows:empty:hidden @2xl/rows:text-sm"
    >
      {{ time }}
    </p>
  </NuxtLink>
</template>
