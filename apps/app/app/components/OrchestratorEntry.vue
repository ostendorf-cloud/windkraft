<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Check, CircleDashed, CircleSlash, CircleX, Undo2 } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// One entry of the log of the orchestrator: what it is about, why, what it changes and what a person
// can do with it. Every text of the orchestrator shows as text, never as markup.
const props = defineProps<{
  entry: Schemas['OrchestratorLogEntry']
  busy: boolean
  /** The proposal answers a version of the task that the page does not show: only declining works. */
  unseen?: boolean
}>()
const emit = defineEmits<{ accept: []; decline: []; takeBack: [] }>()

const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const localePath = useLocalePath()
const id = useId()

const icons = {
  proposed: CircleDashed,
  done: Check,
  declined: CircleSlash,
  refused: CircleSlash,
  failed: CircleX,
  taken_back: Undo2,
}

const operation = computed(() => {
  const key = operationKeys[props.entry.operation]
  return key ? t(key) : props.entry.operation
})
// Some values are values of the contract and show as their words.
const words: Record<string, (value: string | null) => string | null> = {
  level: (value) => value && label('task.level', value),
  enabled: (value) => value && t(`orchestrator.value.${value}`),
  priority_group_id: (value) => value ?? t('orchestrator.value.noGroup'),
}
const rows = computed(() =>
  changeRows(props.entry).map((row) => {
    const word = words[row.field]
    return word ? { ...row, from: word(row.from), to: word(row.to) } : row
  }),
)
const target = computed(() => targetName(props.entry))
const name = computed(() =>
  props.entry.task ? `#${props.entry.task.number} ${props.entry.task.title}` : operation.value,
)
</script>

<template>
  <article
    class="flex min-w-0 flex-col gap-2 rounded-lg border p-4"
    :aria-labelledby="`${id}-title ${id}-task`"
  >
    <div class="flex flex-wrap items-center gap-2">
      <h3 :id="`${id}-title`" class="min-w-0 flex-1 basis-40 font-medium">{{ operation }}</h3>
      <UiBadge :variant="entry.state === 'proposed' ? 'default' : 'secondary'">
        <component :is="icons[entry.state]" aria-hidden="true" />
        {{ label('orchestrator.state', entry.state) }}
      </UiBadge>
    </div>
    <NuxtLink
      v-if="entry.task"
      :id="`${id}-task`"
      :to="localePath(`/tasks/${entry.task.id}`)"
      class="min-w-0 text-sm text-primary underline underline-offset-4 wrap-anywhere"
    >
      {{ name }}
    </NuxtLink>
    <p v-else-if="target" :id="`${id}-task`" class="min-w-0 text-sm wrap-anywhere">{{ target }}</p>
    <p class="text-xs text-muted-foreground">
      {{ label('orchestrator.key', entry.key) }} · {{ format.relative(entry.created_at) }}
    </p>
    <p class="text-sm whitespace-pre-wrap wrap-anywhere">
      <span class="font-medium">{{ t('orchestrator.entry.reason') }}</span> {{ entry.reason }}
    </p>
    <dl v-if="rows.length > 0" class="flex flex-col gap-2 text-sm">
      <div v-for="(row, index) in rows" :key="index" class="min-w-0">
        <dt :id="`${id}-field-${index}`" class="text-muted-foreground wrap-anywhere">
          {{ t(`orchestrator.field.${row.field}`)
          }}<template v-if="row.subject">: {{ row.subject }}</template>
        </dt>
        <dd>
          <div
            tabindex="0"
            role="group"
            :aria-labelledby="`${id}-field-${index}`"
            class="max-h-60 overflow-y-auto whitespace-pre-wrap wrap-anywhere"
          >
            <template v-if="row.from !== null">
              <span class="sr-only">{{ t('orchestrator.entry.before') }}</span>
              <del class="text-muted-foreground">{{ row.from }}</del>
              <span aria-hidden="true"> → </span>
              <span class="sr-only">{{ t('orchestrator.entry.after') }}</span>
            </template>
            {{ row.to ?? t('orchestrator.entry.removed') }}
          </div>
        </dd>
      </div>
    </dl>
    <p v-if="entry.detail" class="text-sm text-muted-foreground wrap-anywhere">{{ entry.detail }}</p>
    <p v-if="entry.decided_by" class="text-sm text-muted-foreground wrap-anywhere">
      {{ t('orchestrator.entry.decidedBy', { name: entry.decided_by.github_login }) }}
      <template v-if="entry.comment">{{ entry.comment }}</template>
    </p>
    <p v-if="entry.state === 'proposed' && unseen" :id="`${id}-unseen`" class="text-sm text-muted-foreground">
      {{ t('orchestrator.entry.unseen') }}
    </p>
    <div v-if="entry.state === 'proposed'" class="flex flex-wrap gap-2">
      <PendingButton
        size="sm"
        :pending="busy"
        :disabled="unseen"
        :aria-describedby="unseen ? `${id}-unseen` : undefined"
        @click="emit('accept')"
        >{{ t('orchestrator.entry.accept') }}</PendingButton
      >
      <PendingButton size="sm" variant="outline" :pending="busy" @click="emit('decline')">{{
        t('orchestrator.entry.decline')
      }}</PendingButton>
    </div>
    <div v-else-if="entry.take_back.possible">
      <PendingButton size="sm" variant="outline" :pending="busy" @click="emit('takeBack')">
        <Undo2 />
        {{ t('orchestrator.entry.takeBack') }}
      </PendingButton>
    </div>
    <p v-else-if="entry.state === 'done' && entry.take_back.reason" class="text-sm text-muted-foreground">
      {{ label('orchestrator.noWayBack', entry.take_back.reason) }}
    </p>
  </article>
</template>
