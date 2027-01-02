<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CirclePause, CircleSlash, Clock, LoaderCircle, Radio } from '@lucide/vue'

// One line that says what the orchestrator does now, and what stays failed.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const settingsLink = useSettingsLink()
const orchestrator = useOrchestratorQuery()
const chat = useChatMutations()

const { $settings } = useNuxtApp()
const waitCommand = 'windkraft orchestrator wait'

// A session that stops asking sends no event, so the page looks at its own clock.
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => {
    now.value = Date.now()
    if (orchestrator.data.value?.mode === 'external') void orchestrator.refetch()
  }, 30_000)
})
onUnmounted(() => clearInterval(timer))

const state = computed(() => (orchestrator.data.value ? chatState(orchestrator.data.value, now.value) : null))
const failed = computed(() => orchestrator.data.value?.failed_events ?? [])
const icons = {
  off: CircleSlash,
  sessionWorking: LoaderCircle,
  sessionWaiting: Radio,
  sessionNone: CircleSlash,
  limit: CirclePause,
  working: LoaderCircle,
  failed: CircleAlert,
  waiting: Clock,
}

async function retry(turnId: string) {
  if (chat.retry.asyncStatus.value === 'loading') return
  try {
    await chat.retry.mutateAsync(turnId)
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <div v-if="state" class="flex flex-col gap-2 text-sm">
    <div role="status" data-testid="chat-state" class="flex flex-wrap items-center gap-x-2 gap-y-1">
      <component
        :is="icons[state.kind]"
        class="size-4 shrink-0"
        :class="{
          'motion-safe:animate-spin': state.kind === 'working' || state.kind === 'sessionWorking',
          'text-destructive': state.kind === 'failed',
        }"
        aria-hidden="true"
      />
      <span v-if="state.kind === 'limit'" class="min-w-0">
        {{ t('chat.state.limit', { time: format.dateTime(state.until) }) }}
      </span>
      <span v-else-if="state.kind === 'sessionWorking' && state.since" class="min-w-0">
        {{ t('chat.state.sessionWorkingSince', { time: format.dateTime(state.since) }) }}
      </span>
      <span v-else-if="state.kind === 'sessionNone' && state.since" class="min-w-0">
        {{ t('chat.state.sessionNoneSince', { time: format.dateTime(state.since) }) }}
      </span>
      <span v-else class="min-w-0">{{ t(`chat.state.${state.kind}`) }}</span>
      <NuxtLink
        v-if="state.kind === 'off'"
        :to="settingsLink('orchestrator')"
        class="underline underline-offset-4"
      >
        {{ t('chat.field.offLink') }}
      </NuxtLink>
      <PendingButton
        v-if="state.kind === 'failed'"
        variant="outline"
        size="sm"
        :pending="chat.retry.asyncStatus.value === 'loading'"
        @click="retry(state.turnId)"
      >
        {{ t('states.error.retry') }}
      </PendingButton>
    </div>
    <p v-if="state.kind === 'sessionNone'" class="text-muted-foreground wrap-anywhere">
      {{ t('chat.state.startSession') }}
      <code class="rounded bg-muted px-1 py-0.5 text-foreground">{{ waitCommand }}</code>
      <a
        :href="orchestratorGuideUrl($settings.docs_url)"
        target="_blank"
        rel="noreferrer"
        class="underline underline-offset-4"
      >
        {{ t('chat.state.sessionGuide') }}
      </a>
    </p>
    <p v-if="state.kind === 'failed' && state.detail" class="text-muted-foreground wrap-anywhere">
      {{ state.detail }}
    </p>
    <details v-if="failed.length > 0">
      <summary class="cursor-pointer py-1">
        {{ t('chat.state.closed', { count: failed.length }, failed.length) }}
      </summary>
      <ul class="flex flex-col gap-1 pl-4 text-muted-foreground">
        <li v-for="(event, index) in failed" :key="index" class="wrap-anywhere">
          {{ format.dateTime(event.at) }} · {{ event.detail || event.kind }}
        </li>
      </ul>
    </details>
  </div>
</template>
