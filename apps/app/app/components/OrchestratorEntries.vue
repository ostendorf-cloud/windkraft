<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Entries of the log of the orchestrator with what a person can do with them. The page of the
// orchestrator, the inbox and a task use it.
const props = defineProps<{
  entries: Schemas['OrchestratorLogEntry'][]
  /**
   * The request a proposal to answer may be accepted for: the one the person sees beside it, null
   * when they see none. Left out where the page shows no task text.
   */
  answerable?: string | null
}>()
/** Accepting it would answer a request the person does not see. */
const unseen = (entry: Schemas['OrchestratorLogEntry']) =>
  props.answerable !== undefined &&
  entry.operation === 'respondToTask' &&
  entry.request.request_id !== props.answerable
/** A proposal was accepted or declined. */
const emit = defineEmits<{ decided: [] }>()

const decisions = useTemplateRef<{
  busy: boolean
  accept: (entry: Schemas['OrchestratorLogEntry']) => void
  open: (entry: Schemas['OrchestratorLogEntry'], kind: 'decline' | 'takeBack') => void
}>('decisions')
</script>

<template>
  <div v-if="entries.length > 0" class="flex min-w-0 flex-col gap-3">
    <OrchestratorEntry
      v-for="entry in entries"
      :key="entry.id"
      :entry="entry"
      :busy="decisions?.busy ?? false"
      :unseen="unseen(entry)"
      @accept="decisions?.accept(entry)"
      @decline="decisions?.open(entry, 'decline')"
      @take-back="decisions?.open(entry, 'takeBack')"
    />
  </div>
  <OrchestratorDecisions ref="decisions" @decided="emit('decided')" />
</template>
