<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Bell, BellRing } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// How urgent the notification of a waiting item is. The bell and the hidden text keep it apart from
// the priority of the task, which has the word "Urgent" too. A normal item shows nothing, and so
// does every item while the orchestrator is off.
const props = defineProps<{ level: Schemas['NotificationLevel'] }>()

const { t } = useI18n()
const label = useEnumLabel()
const orchestrator = useOrchestratorQuery()

const shown = computed(() => {
  const mode = orchestrator.data.value?.mode
  return props.level !== 'normal' && mode !== undefined && mode !== 'off'
})
const word = computed(() => label('task.level', props.level))
const name = computed(() => t('task.levelBadge', { level: word.value.toLocaleLowerCase() }))
</script>

<template>
  <UiBadge
    v-if="shown"
    :variant="level === 'urgent' ? 'destructive' : 'outline'"
    :title="name"
    data-testid="item-level"
  >
    <component :is="level === 'urgent' ? BellRing : Bell" aria-hidden="true" />
    <span aria-hidden="true">{{ word }}</span>
    <span class="sr-only">{{ name }}</span>
  </UiBadge>
</template>
