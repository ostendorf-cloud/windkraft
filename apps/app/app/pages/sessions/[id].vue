<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Square } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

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
    // A run that belongs to no task has no number.
    const owner = sessionOwnerKey(value)
    return owner ? t(owner) : `#${value.task_number}`
  },
})

// The run whose terminal shows is in the URL. Without one it is the latest.
const chosen = useQueryParam('run')
const run = computed(
  () => session.value?.runs.find((item) => item.id === chosen.value) ?? session.value?.runs.at(-1) ?? null,
)

const running = (item: Schemas['Run']) => ['starting', 'running'].includes(item.state)

const stopping = ref<Schemas['Run'] | null>(null)
const stopOpen = computed({
  get: () => stopping.value !== null,
  set: (value: boolean) => {
    if (!value) stopping.value = null
  },
})

const remember = useOpener(() => stopOpen.value)
function askStop(item: Schemas['Run'], button: HTMLElement) {
  remember(button)
  stopping.value = item
}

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
  <ViewFrame
    :title="t('nav.sessions')"
    :status="status === 'empty' ? 'error' : status"
    shape="detail"
    :error="query.error.value"
    :back="{ to: localePath('/sessions'), label: t('nav.sessions') }"
    @retry="query.refetch()"
  >
    <template v-if="status === 'content' && session" #title>
      <span v-if="!sessionOwnerKey(session)" class="tabular-nums text-muted-foreground"
        >#{{ session.task_number }}</span
      >
      {{
        sessionOwnerKey(session) ? t(sessionOwnerKey(session)!) : (session.task_title ?? session.step_name)
      }}
    </template>
    <template v-if="status === 'content' && session" #intro>
      <p class="wrap-anywhere">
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
    </template>

    <template v-if="session">
      <section class="flex flex-col gap-2" :aria-label="t('session.runs')">
        <h2 class="text-sm font-semibold">{{ t('session.runs') }}</h2>
        <p v-if="session.runs.length === 0" class="text-sm text-muted-foreground">
          {{ t('session.noRuns') }}
        </p>
        <ul v-else class="flex flex-col gap-2">
          <li
            v-for="item in session.runs"
            :key="item.id"
            :data-layout-rows="running(item) ? 'active-run' : undefined"
          >
            <ListRow :title="t('session.attempt', { attempt: item.attempt })" :selected="item.id === run?.id">
              <template #media>
                <RotorMark v-if="running(item)" turning />
              </template>
              <template #line>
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
              </template>
              <template #details>
                <RunTokenStatus :run="item" :provider="session.agent_type" />
                <RunContext :run="item" />
              </template>
              <template #badges>
                <UiBadge
                  :variant="item.state === 'failed' || item.state === 'lost' ? 'destructive' : 'outline'"
                >
                  {{ label('run.state', item.state) }}
                </UiBadge>
              </template>
              <template #action>
                <UiButton
                  variant="outline"
                  size="sm"
                  :aria-pressed="item.id === run?.id"
                  @click="chosen = item.id"
                >
                  {{ t('session.showTerminal') }}
                </UiButton>
              </template>
              <template v-if="running(item)" #menu>
                <RowMenu v-slot="{ choose }" :name="t('session.attempt', { attempt: item.attempt })">
                  <UiDropdownMenuItem
                    variant="destructive"
                    @select="choose((button) => askStop(item, button))"
                  >
                    <Square />
                    {{ t('run.stop.button') }}
                  </UiDropdownMenuItem>
                </RowMenu>
              </template>
            </ListRow>
          </li>
        </ul>
      </section>

      <RunTerminal v-if="run" :key="run.id" :run="run" />
    </template>

    <template #dialogs>
      <ConfirmDialog
        v-model:open="stopOpen"
        :title="t('run.stop.title')"
        :description="t('run.stop.lost')"
        :confirm-label="t('run.stop.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="stopping && stop(stopping)"
      />
    </template>
  </ViewFrame>
</template>
