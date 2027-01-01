<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
// One agent program of a runner with one account: the slots in use and the sign-in. An action shows only
// when there is something to do. It reflows by the width of the card, not of the window.
const props = defineProps<{ row: ProgramRow; runner: Schemas['Runner'] }>()
const emit = defineEmits<{
  signIn: [row: ProgramRow]
  help: [row: ProgramRow]
  check: []
}>()

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const program = computed(() => t(`signIn.agent.${props.row.agentType}`))
const badge = computed(() => signInBadge(props.row.signIn))
const end = computed(() => signInEnd(props.row.signIn))
const toDo = computed(() => needsSignIn(props.row))
const slots = computed(() =>
  t(
    'runners.slots',
    { used: props.row.used ?? t('runners.metrics.unknown'), n: props.row.slots },
    props.row.slots,
  ),
)

// The actions leave the row when there is nothing left to do, for example while a check runs. The focus
// stays on the sign-in of the row then. The watcher runs before the buttons are gone.
const signInCell = useTemplateRef<HTMLElement>('signInCell')
watch(toDo, async (needed) => {
  if (needed || !signInCell.value?.contains(document.activeElement)) return
  await nextTick()
  signInCell.value?.focus()
})

const badgeKey: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}
</script>

<template>
  <li
    class="grid gap-x-4 gap-y-2 text-sm @md:grid-cols-2 @md:items-center @2xl:grid-cols-[9rem_minmax(0,1fr)_9rem_minmax(0,1.4fr)]"
    :data-layout-rows="row.account === null ? 'unassigned' : undefined"
    :data-testid="`runner-program-${row.id}`"
  >
    <span class="flex min-w-0 items-center gap-2 font-medium">
      <span aria-hidden="true"><ProviderLogo :provider="row.agentType" /></span>
      {{ program }}
    </span>
    <span class="flex min-w-0 flex-wrap items-baseline gap-x-1 wrap-anywhere">
      <span v-if="row.account !== null">{{ row.account }}</span>
      <template v-else>
        <span class="text-destructive">{{ t('runner.accounts.none') }}</span>
        <NuxtLink :to="localePath('/providers')" class="underline underline-offset-4">{{
          t('runner.accounts.put')
        }}</NuxtLink>
      </template>
    </span>
    <span class="flex flex-col gap-1">
      <UiProgress
        v-if="row.percent !== null"
        :model-value="row.percent"
        :aria-label="t('runners.slotsLabel', { program })"
      />
      <span class="tabular-nums">{{ slots }}</span>
    </span>
    <MissingProgram
      v-if="programMissing(runner, row.agentType, row.signIn)"
      :runner="runner"
      :agent="row.agentType"
    />
    <span
      v-else-if="hasLogin(row.agentType)"
      ref="signInCell"
      tabindex="-1"
      class="flex min-w-0 flex-wrap items-center gap-2 rounded-md outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      data-testid="runner-sign-in"
    >
      <UiBadge :variant="signInVariant(badge)" :data-testid="`sign-in-${row.id}`">{{
        t(badgeKey[badge])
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
    </span>
  </li>
</template>
