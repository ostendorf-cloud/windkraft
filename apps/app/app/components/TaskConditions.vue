<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CircleCheck, Clock, X } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The start conditions of a task: what it waits for, how far each one is, and a button that removes
// one. A condition that failed holds the task until a person removes it. Text that came from a
// plan or from the outside (a URL, an answer of a server) shows as plain text.
const props = defineProps<{ task: Schemas['Task'] }>()

const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useTaskMutations()
const localePath = useLocalePath()

const asking = ref<Schemas['Condition'] | null>(null)
const confirming = computed({
  get: () => asking.value !== null,
  set: (open: boolean) => {
    if (!open) asking.value = null
  },
})

function what(condition: Schemas['Condition']): string {
  return condition.target ?? condition.depends_on?.title ?? ''
}

async function remove() {
  const condition = asking.value
  if (!condition) return
  try {
    await mutations.removeCondition.mutateAsync({ id: props.task.id, conditionId: condition.id })
    notify.success(t('task.conditions.removed'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <section
    v-if="task.conditions.length > 0"
    class="flex flex-col gap-3"
    :aria-labelledby="`conditions-${task.id}`"
  >
    <div class="flex flex-col gap-1">
      <h2 :id="`conditions-${task.id}`" class="text-base font-semibold">{{ t('task.conditions.title') }}</h2>
      <p class="text-sm text-muted-foreground">{{ t('task.conditions.hint') }}</p>
    </div>
    <ul class="flex flex-col gap-2">
      <li
        v-for="condition in task.conditions"
        :key="condition.id"
        class="flex items-start justify-between gap-3 rounded-md border p-3 text-sm"
      >
        <div class="flex min-w-0 flex-col gap-1">
          <p class="flex flex-wrap items-center gap-2 font-medium">
            <CircleCheck
              v-if="condition.state === 'satisfied'"
              class="size-4 text-primary"
              aria-hidden="true"
            />
            <CircleAlert
              v-else-if="condition.state === 'failed'"
              class="size-4 text-destructive"
              aria-hidden="true"
            />
            <Clock v-else class="size-4 text-muted-foreground" aria-hidden="true" />
            <span>{{ label('task.condition.kind', condition.kind) }}</span>
            <UiBadge variant="secondary">{{ label('task.condition.state', condition.state) }}</UiBadge>
          </p>
          <p v-if="condition.depends_on" class="break-words">
            <NuxtLink
              :to="localePath(`/tasks/${condition.depends_on.id}`)"
              class="text-primary underline underline-offset-4"
            >
              {{ t('task.number', { number: condition.depends_on.number }) }}
            </NuxtLink>
            {{ condition.depends_on.title }}
            <span class="text-muted-foreground">({{ label('task.state', condition.depends_on.state) }})</span>
          </p>
          <p v-else-if="what(condition)" class="font-mono text-xs break-all">{{ what(condition) }}</p>
          <p v-if="condition.expect" class="text-muted-foreground break-words">
            {{ t('task.conditions.expect', { value: condition.expect }) }}
          </p>
          <p v-if="condition.json_field" class="text-muted-foreground break-words">
            {{ t('task.conditions.jsonField', { path: condition.json_field }) }}
          </p>
          <p v-if="condition.state !== 'satisfied'" class="text-muted-foreground">
            {{ t('task.conditions.deadline', { date: format.dateTime(condition.deadline_at) }) }}
          </p>
          <p
            v-if="condition.last_detail && condition.state !== 'satisfied'"
            class="text-muted-foreground break-words"
          >
            {{ t('task.conditions.lastDetail', { detail: condition.last_detail }) }}
          </p>
        </div>
        <UiButton
          variant="ghost"
          size="icon-sm"
          :aria-label="t('task.conditions.remove')"
          :disabled="mutations.removeCondition.isLoading.value"
          @click="asking = condition"
        >
          <X />
        </UiButton>
      </li>
    </ul>

    <ConfirmDialog
      v-model:open="confirming"
      :title="t('task.conditions.confirm.title')"
      :description="t('task.conditions.confirm.text', { number: task.number })"
      :confirm-label="t('task.conditions.confirm.action')"
      :cancel-label="t('task.conditions.confirm.keep')"
      @confirm="remove"
    />
  </section>
</template>
