<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft, Square } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useAdminMutations()

const id = computed(() => String(route.params.id))
const query = useSessionQuery(id)
const session = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (session.value ? 1 : 0))
useHead({
  title: () => {
    const value = session.value
    if (!value) return t('nav.sessions')
    // A sorting and a turn of the orchestrator have no number, and a turn of a chat has that of its chat.
    const owner = sessionOwnerKey(value)
    return owner ? t(owner) : `#${value.task_number ?? value.initiative_number}`
  },
})

// The run whose terminal shows is in the URL. Without one it is the latest.
const chosen = useQueryParam('run')
const run = computed(
  () => session.value?.runs.find((item) => item.id === chosen.value) ?? session.value?.runs.at(-1) ?? null,
)

const running = (item: Schemas['Run']) => ['starting', 'running'].includes(item.state)

const errorText = computed(() =>
  query.error.value instanceof ApiError ? t(errorMessageKey(query.error.value.code)) : t('errors.network'),
)

const stopping = ref<Schemas['Run'] | null>(null)
const stopOpen = computed({
  get: () => stopping.value !== null,
  set: (value: boolean) => {
    if (!value) stopping.value = null
  },
})

async function stop(item: Schemas['Run']) {
  try {
    await mutations.stopRun.mutateAsync(item.id)
    notify.success(t('run.stop.done'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath('/sessions')">
          <ArrowLeft />
          {{ t('nav.sessions') }}
        </NuxtLink>
      </UiButton>
    </div>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-8 w-1/2" />
      <UiSkeleton class="h-32" />
      <UiSkeleton class="h-64" />
    </div>
    <UiAlert v-else-if="status === 'error' || status === 'empty'" variant="destructive" role="alert">
      <UiAlertTitle>{{ t('states.error.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ errorText }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>

    <template v-else-if="session">
      <header class="flex flex-col gap-1">
        <h1 tabindex="-1" class="text-xl font-semibold break-words outline-none">
          <span v-if="!sessionOwnerKey(session)" class="tabular-nums text-muted-foreground"
            >#{{ session.task_number ?? session.initiative_number }}</span
          >
          {{
            sessionOwnerKey(session)
              ? t(sessionOwnerKey(session)!)
              : (session.task_title ?? session.step_name)
          }}
        </h1>
        <p class="text-sm wrap-anywhere text-muted-foreground">
          <template v-if="session.projects.length">{{ sessionProjects(session) }} · </template>
          {{ session.step_name }} · {{ sessionAgent(session, thinkingLine(t, session.thinking)) }} ·
          {{ session.runner_name }} ·
          <NuxtLink
            v-if="session.task_id"
            :to="localePath(`/tasks/${session.task_id}`)"
            class="text-primary underline underline-offset-4"
          >
            {{ t('session.openTask') }}
          </NuxtLink>
        </p>
      </header>

      <section class="flex flex-col gap-2" :aria-label="t('session.runs')">
        <h2 class="text-sm font-semibold">{{ t('session.runs') }}</h2>
        <p v-if="session.runs.length === 0" class="text-sm text-muted-foreground">
          {{ t('session.noRuns') }}
        </p>
        <ul v-else class="flex flex-col gap-2">
          <li v-for="item in session.runs" :key="item.id">
            <UiItem variant="outline" size="sm" :class="item.id === run?.id ? 'bg-accent' : ''">
              <UiItemMedia class="w-5">
                <RotorMark v-if="running(item)" turning />
              </UiItemMedia>
              <UiItemContent>
                <UiItemTitle>
                  {{ t('session.attempt', { attempt: item.attempt }) }}
                  <UiBadge
                    :variant="item.state === 'failed' || item.state === 'lost' ? 'destructive' : 'outline'"
                  >
                    {{ label('run.state', item.state) }}
                  </UiBadge>
                </UiItemTitle>
                <UiItemDescription class="line-clamp-none">
                  <template v-if="item.outcome"
                    >{{ t('session.outcome', { outcome: humanizeKey(item.outcome) }) }} ·
                  </template>
                  <template v-if="item.failure">
                    {{ label('run.failure', item.failure) }}
                    <template v-if="item.failure_detail"> ({{ item.failure_detail }})</template>
                    ·
                  </template>
                  <template v-if="item.exit_code !== null && item.exit_code !== undefined">
                    {{ t('session.exitCode', { code: item.exit_code }) }} ·
                  </template>
                  <template v-if="item.started_at">{{
                    t('session.started', { time: format.dateTime(item.started_at) })
                  }}</template>
                  <template v-if="item.ended_at">
                    · {{ t('session.ended', { time: format.dateTime(item.ended_at) }) }}</template
                  >
                  · {{ format.bytes(item.recording_size) }}
                  <template v-if="item.usage"> · <RunUsage :usage="item.usage" /> </template>
                  <template v-if="item.release">
                    ·
                    <template v-if="item.workflow_id">
                      <NuxtLink :to="localePath(`/workflows/${item.workflow_id}`)" class="underline">{{
                        t('session.workflow', { version: item.workflow_revision })
                      }}</NuxtLink>
                      ·
                    </template>
                    {{ t('session.release', { release: item.release }) }}
                  </template>
                  <template v-if="item.skills_commit">
                    ·
                    {{
                      t('session.rules', {
                        repository: item.skills_repository_url,
                        commit: item.skills_commit.slice(0, 7),
                      })
                    }}
                  </template>
                </UiItemDescription>
              </UiItemContent>
              <UiItemActions>
                <UiButton
                  variant="outline"
                  size="sm"
                  :aria-pressed="item.id === run?.id"
                  @click="chosen = item.id"
                >
                  {{ t('session.showTerminal') }}
                </UiButton>
                <UiButton v-if="running(item)" variant="outline" size="sm" @click="stopping = item">
                  <Square />
                  {{ t('run.stop.button') }}
                </UiButton>
              </UiItemActions>
            </UiItem>
          </li>
        </ul>
      </section>

      <RunTerminal v-if="run" :key="run.id" :run="run" />
    </template>

    <ConfirmDialog
      v-model:open="stopOpen"
      :title="t('run.stop.title')"
      :description="t('run.stop.lost')"
      :confirm-label="t('run.stop.confirm')"
      :cancel-label="t('dialog.cancel')"
      @confirm="stopping && stop(stopping)"
    />
  </div>
</template>
