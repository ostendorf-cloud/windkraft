<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { X } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What a task waits for, what comes before that and what waits for the task. Titles are untrusted
// text and show as text.
const props = defineProps<{ task: Schemas['Task']; level: 'h2' | 'h3' }>()

const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useTaskMutations()
const projects = useProjectListQuery(false)
const projectName = (id: string) => projects.items.value.find((item) => item.id === id)?.name

const held = computed(() => props.task.state === 'active' && props.task.actions.includes('start_anyway'))
const finished = computed(() => props.task.state === 'done' || props.task.state === 'canceled')
const shown = computed(() => props.task.blocked_by.length > 0 || props.task.blocking.length > 0)
const busy = ref(false)

async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true
  try {
    await action()
    notify.success(done)
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
const startAnyway = () =>
  run(() => mutations.startAnyway.mutateAsync(props.task.id), t('dependencies.startedAnyway'))
const remove = (id: string) =>
  run(
    () =>
      mutations.update.mutateAsync({
        id: props.task.id,
        changes: {
          blocked_by: props.task.blocked_by.filter((item) => item.id !== id).map((item) => item.id),
        },
      }),
    t('dependencies.removed'),
  )

const groups = computed(() => [
  {
    key: 'waitsFor',
    title: t('dependencies.waitsFor'),
    links: props.task.blocked_by,
    removable: !finished.value,
  },
  { key: 'blocks', title: t('dependencies.blocks'), links: props.task.blocking, removable: false },
])
</script>

<template>
  <section v-if="shown" class="flex flex-col gap-4" :aria-label="t('dependencies.title')">
    <UiAlert v-if="held">
      <UiAlertDescription class="flex flex-col items-start gap-2">
        <p>{{ t('dependencies.held') }}</p>
        <UiButton variant="outline" size="sm" :disabled="busy" @click="startAnyway">
          {{ t('task.action.startAnyway') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <template v-for="group in groups" :key="group.key">
      <div v-if="group.links.length" class="flex flex-col gap-2">
        <component :is="level" class="text-sm font-semibold">{{ group.title }}</component>
        <ul class="flex flex-col gap-2" :aria-label="group.title">
          <li v-for="link in group.links" :key="link.id" class="flex min-w-0 items-start gap-2 text-sm">
            <div class="flex min-w-0 flex-1 flex-col gap-1">
              <NuxtLink
                :to="localePath(`/tasks/${link.id}`)"
                class="min-w-0 text-primary underline underline-offset-4 wrap-anywhere"
              >
                <span class="tabular-nums">#{{ link.number }}</span> {{ link.title }}
              </NuxtLink>
              <span class="flex flex-wrap items-center gap-2 text-muted-foreground">
                <span v-if="projectName(link.project_id)" class="min-w-0 wrap-anywhere">
                  {{ projectName(link.project_id) }}
                </span>
                <TaskStateBadge :state="link.state" />
                <UiBadge v-if="link.created_by === 'agent'" variant="secondary">
                  {{ t('dependencies.byAgent') }}
                </UiBadge>
                <UiBadge v-if="link.created_by === 'orchestrator'" variant="secondary">
                  {{ t('dependencies.byOrchestrator') }}
                </UiBadge>
                <UiBadge v-if="link.waived" variant="outline">{{ t('dependencies.waived') }}</UiBadge>
              </span>
            </div>
            <UiButton
              v-if="group.removable"
              variant="ghost"
              size="icon-sm"
              :disabled="busy"
              :aria-label="t('dependencies.remove', { number: link.number })"
              @click="remove(link.id)"
            >
              <X />
            </UiButton>
          </li>
        </ul>
        <p v-if="group.key === 'waitsFor' && task.blocked_by_indirect.length" class="text-sm">
          <span class="text-muted-foreground">{{ t('dependencies.beforeThat') }}</span>
          <template v-for="(link, index) in task.blocked_by_indirect" :key="link.id">
            {{ ' '
            }}<NuxtLink
              :to="localePath(`/tasks/${link.id}`)"
              :title="link.title"
              class="tabular-nums text-primary underline underline-offset-4"
              >#{{ link.number }}</NuxtLink
            ><span v-if="index < task.blocked_by_indirect.length - 1">,</span>
          </template>
        </p>
      </div>
    </template>
  </section>
</template>
