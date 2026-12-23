<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CircleCheck, CircleDashed, Loader, SkipForward } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The steps of an operation on a host with the state, the message and the duration of each. The page
// reads the operation again on every `host` event, so the list changes while the steps run.
const props = defineProps<{
  operation: Schemas['HostOperation']
  connection?: Schemas['HostConnection']
}>()
const { t, te } = useI18n()
const format = useFormat()

function icon(state: Schemas['HostStepState']) {
  switch (state) {
    case 'succeeded':
      return CircleCheck
    case 'failed':
      return CircleAlert
    case 'running':
      return Loader
    case 'skipped':
      return SkipForward
    default:
      return CircleDashed
  }
}

// A step of an update or a removal can have its own text: the step user creates the user in a setup and deletes it in a removal.
function label(key: string): string {
  // A host that was added with its command has no SSH connection and no host key. A move runs
  // through the service too, while the host still counts as an SSH host.
  if (key === 'connect' && (props.connection === 'command' || props.operation.kind === 'move'))
    return t('host.step.connectService')
  for (const id of [`host.step.${props.operation.kind}.${key}`, `host.step.${key}`]) {
    if (te(id)) return t(id)
  }
  return key
}

function seconds(step: Schemas['HostStep']): string {
  const ms = stepMillis(step)
  return ms === null ? '' : t('host.step.duration', { seconds: format.number(Math.round(ms / 100) / 10) })
}
</script>

<template>
  <section :aria-label="t('host.operation.label', { kind: t(`host.operation.kind.${operation.kind}`) })">
    <p class="mb-2 text-sm font-medium" data-testid="host-operation-state">
      {{ t(`host.operation.state.${operation.state}`) }}
    </p>
    <ol class="flex flex-col gap-2">
      <li
        v-for="step in operation.steps"
        :key="step.key"
        class="flex items-start gap-2 text-sm"
        :data-testid="`host-step-${step.key}`"
        :data-state="step.state"
      >
        <component
          :is="icon(step.state)"
          class="mt-0.5 size-4 shrink-0"
          :class="[
            step.state === 'succeeded' && 'text-primary',
            step.state === 'failed' && 'text-destructive',
            step.state === 'running' && 'animate-spin',
            (step.state === 'pending' || step.state === 'skipped') && 'text-muted-foreground',
          ]"
          aria-hidden="true"
        />
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{ label(step.key) }}
            <span class="sr-only">: {{ t(`host.step.state.${step.state}`) }}</span>
          </p>
          <!-- A message can have several lines, such as warnings with the screen of a program. -->
          <p v-if="step.message" class="break-words whitespace-pre-line text-muted-foreground">
            {{ step.message }}
          </p>
        </div>
        <span v-if="seconds(step)" class="shrink-0 text-muted-foreground tabular-nums">{{
          seconds(step)
        }}</span>
      </li>
    </ol>
  </section>
</template>
