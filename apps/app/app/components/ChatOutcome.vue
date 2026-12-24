<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Ban, Check, CircleDashed, CircleSlash, CircleX, Clock, LoaderCircle, Undo2 } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What came of a message: every action with its state, and the way back where the log has one.
defineProps<{ actions: Schemas['OrchestratorMessageAction'][] }>()
const emit = defineEmits<{ takeBack: [entry: Schemas['OrchestratorLogEntry']] }>()

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()

const icons = {
  pending: Clock,
  done: Check,
  proposed: CircleDashed,
  refused: CircleSlash,
  failed: CircleX,
  dropped: Ban,
  declined: CircleSlash,
  taken_back: Undo2,
}

// A round of opinions that started is done as an action, so its own state says more.
const roundIcons = { running: LoaderCircle, done: Check, failed: CircleX, canceled: Ban }

function state(action: Schemas['OrchestratorMessageAction']) {
  if (action.state === 'done' && action.round) {
    return { icon: roundIcons[action.round], text: t(`opinions.state.${action.round}`) }
  }
  return { icon: icons[action.state], text: label('orchestrator.actionState', action.state) }
}

function operation(name: string): string {
  const key = operationKeys[name]
  return key ? t(key) : name
}
</script>

<template>
  <ul class="flex flex-col divide-y rounded-md border" :aria-label="t('chat.outcome.label')">
    <li
      v-for="action in actions"
      :key="`${action.turn_id}-${action.position}`"
      class="flex min-w-0 flex-col gap-1 p-3"
    >
      <div class="flex flex-wrap items-center gap-2">
        <span class="min-w-0 flex-1 basis-40 font-medium">{{ operation(action.operation) }}</span>
        <UiBadge :variant="action.state === 'proposed' ? 'default' : 'secondary'">
          <component :is="state(action).icon" aria-hidden="true" />
          {{ state(action).text }}
        </UiBadge>
      </div>
      <NuxtLink
        v-if="action.task"
        :to="localePath(`/tasks/${action.task.id}`)"
        class="min-w-0 text-primary underline underline-offset-4 wrap-anywhere"
      >
        #{{ action.task.number }} {{ action.task.title }}
      </NuxtLink>
      <p class="whitespace-pre-wrap text-muted-foreground wrap-anywhere">{{ action.reason }}</p>
      <p v-if="action.detail" class="wrap-anywhere">{{ action.detail }}</p>
      <div v-if="action.state === 'proposed'">
        <NuxtLink :to="localePath('/orchestrator')" class="text-primary underline underline-offset-4">
          {{ t('chat.outcome.decide') }}
        </NuxtLink>
      </div>
      <div v-else-if="action.entry?.take_back.possible">
        <UiButton size="sm" variant="outline" @click="emit('takeBack', action.entry!)">
          <Undo2 />
          {{ t('orchestrator.entry.takeBack') }}
        </UiButton>
      </div>
    </li>
  </ul>
</template>
