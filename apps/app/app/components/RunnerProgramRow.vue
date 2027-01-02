<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One agent program of a runner with one account and its slots in use. The sign-in shows only when there is
// something to do or to know about it; a login that works stands in the details of the card.
const props = defineProps<{ row: ProgramRow; runner: Schemas['Runner'] }>()
const emit = defineEmits<{
  signIn: [row: ProgramRow]
  help: [row: ProgramRow]
  check: []
}>()

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const program = computed(() => t(`providers.name.${props.row.agentType}`))
const badge = computed(() => signInBadge(props.row.signIn))
const end = computed(() => signInEnd(props.row.signIn))
const toDo = computed(() => needsSignIn(props.row))
const count = computed(() =>
  t('runners.slotCount', { used: props.row.used ?? t('runners.metrics.unknown'), n: props.row.slots }),
)
// One part for each slot. More than these would not fit, a bar shows them then.
const maxParts = 8
const parts = computed(() =>
  Array.from({ length: props.row.slots }, (_, index) => index < (props.row.used ?? 0)),
)
const showsSignIn = computed(
  () =>
    hasLogin(props.row.agentType) &&
    (toDo.value ||
      end.value?.warn ||
      badge.value === 'checking' ||
      runnerOutdated(props.row.signIn) ||
      !!codexSignOut(props.row.agentType, props.row.signIn)),
)

// The actions leave the row when there is nothing left to do, for example while a check runs. The focus
// stays on the sign-in of the row then. The watcher runs before the buttons are gone.
const signInCell = useTemplateRef<HTMLElement>('signInCell')
watch(toDo, async (needed) => {
  if (needed || !signInCell.value?.contains(document.activeElement)) return
  await nextTick()
  signInCell.value?.focus()
})
</script>

<template>
  <li
    class="grid grid-cols-[1.75rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 border-t py-3 text-sm"
    :data-layout-rows="row.account === null ? 'unassigned' : undefined"
    :data-testid="`runner-program-${row.id}`"
  >
    <EntityMark :provider="row.agentType" small />
    <span class="min-w-0 wrap-anywhere">
      <span class="text-[14.5px] font-semibold">{{ program }}</span>{{ ' ' }}
      <span v-if="row.account !== null" class="text-muted-foreground">{{ row.account }}</span>
      <template v-else>
        <span class="text-destructive">{{ t('runner.accounts.none') }}</span>{{ ' ' }}
        <NuxtLink :to="localePath('/providers')" class="inline-block underline underline-offset-4">{{
          t('runner.accounts.put')
        }}</NuxtLink>
      </template>
    </span>
    <span class="flex items-center gap-2.5" data-testid="runner-slots">
      <span class="text-muted-foreground tabular-nums">{{ count }}</span>
      <span v-if="parts.length > 0 && parts.length <= maxParts" class="flex gap-1" aria-hidden="true">
        <span
          v-for="(used, index) in parts"
          :key="index"
          class="h-2.5 rounded-sm"
          :class="[used ? 'bg-primary' : 'bg-muted', parts.length > 3 ? 'w-3.5 @md:w-5.5' : 'w-5.5']"
        />
      </span>
      <UiProgress
        v-else-if="row.percent !== null && parts.length > maxParts"
        class="w-24"
        :model-value="row.percent"
        :aria-label="t('runners.slotsLabel', { program })"
      />
    </span>
    <MissingProgram
      v-if="programMissing(runner, row.agentType, row.signIn)"
      :runner="runner"
      :agent="row.agentType"
      class="col-span-2 col-start-2"
    />
    <span
      v-else-if="hasLogin(row.agentType)"
      ref="signInCell"
      tabindex="-1"
      class="col-span-2 col-start-2 flex min-w-0 flex-wrap items-center gap-2 rounded-md outline-none empty:hidden focus-visible:ring-3 focus-visible:ring-ring/50"
      data-testid="runner-sign-in"
      ><template v-if="showsSignIn">
        <UiBadge :variant="signInVariant(badge)" :data-testid="`sign-in-now-${row.id}`">{{
          t(signInKeys[badge])
        }}</UiBadge>
        <UiBadge v-if="end?.warn" variant="destructive">{{
          t('runner.signIn.ends', { date: format.date(end.at) })
        }}</UiBadge>
        <span
          v-if="codexSignOut(row.agentType, row.signIn)"
          class="basis-full break-words"
          data-testid="codex-sign-out"
          >{{ t(codexSignOut(row.agentType, row.signIn)!) }}</span
        >
        <span v-if="runnerOutdated(row.signIn)" class="basis-full" data-testid="runner-outdated">{{
          t('runner.signIn.outdated')
        }}</span>
        <span v-if="row.signIn.state === 'signed_out'" class="basis-full">{{ t('signIn.wait') }}</span>
        <template v-if="toDo">
          <UiButton
            v-if="signsInFromApp(row.agentType)"
            variant="outline"
            size="sm"
            :disabled="!runner.connected"
            @click="emit('signIn', row)"
            >{{
              row.signIn.state === 'signed_in' ? t('runner.signIn.again') : t('runner.signIn.button')
            }}</UiButton
          >
          <UiButton
            v-else-if="hostCommand(row.agentType)"
            variant="outline"
            size="sm"
            @click="emit('help', row)"
            >{{ t('runner.signIn.how') }}</UiButton
          >
          <UiButton variant="ghost" size="sm" :disabled="!runner.connected" @click="emit('check')">{{
            t('runner.signIn.check')
          }}</UiButton>
        </template>
      </template></span
    >
  </li>
</template>
