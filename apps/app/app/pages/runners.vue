<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const { $settings } = useNuxtApp()
useHead({ title: () => t('nav.runners') })

const { query, items } = useRunnerListQuery()
const status = useViewState(query, () => items.value.length)

type Runner = Schemas['Runner']
function stateLabel(runner: Runner): string {
  if (!runner.enabled) return t('runners.state.disabled')
  return runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
}
function variant(runner: Runner) {
  if (!runner.enabled) return 'outline'
  return runner.connected ? 'secondary' : 'destructive'
}

// The latest host metrics as one line. A value the runner could not read shows a dash.
function refusal(runner: Runner): { reason: string; until: string } | null {
  const refused = runner.refused
  if (!refused || new Date(refused.until).getTime() <= Date.now()) return null
  return refused
}

function metricsLine(runner: Runner): string {
  const view = metricsLineView(runner.metrics)
  if (!view) return ''
  const unknown = t('runners.metrics.unknown')
  const orDash = <T,>(value: T | null, show: (v: T) => string) => (value === null ? unknown : show(value))
  return t('runners.metrics.line', {
    cpu: orDash(view.cpuPercent, format.percent),
    ramUsed: orDash(view.memoryUsedGb, format.gigabytes),
    ramTotal: orDash(view.memoryTotalGb, format.gigabytes),
    diskUsed: orDash(view.diskUsedGb, format.gigabytes),
    diskTotal: orDash(view.diskTotalGb, format.gigabytes),
    uptime: orDash(view.uptimeSeconds, format.duration),
  })
}

const creating = ref(false)
const showingMetrics = ref<Runner | null>(null)
const metricsOpen = computed({
  get: () => showingMetrics.value !== null,
  set: (value: boolean) => {
    if (!value) showingMetrics.value = null
  },
})
const editing = ref<Runner | null>(null)
const editOpen = computed({
  get: () => editing.value !== null,
  set: (value: boolean) => {
    if (!value) editing.value = null
  },
})
const rotating = ref<Runner | null>(null)
const rotateOpen = computed({
  get: () => rotating.value !== null,
  set: (value: boolean) => {
    if (!value) rotating.value = null
  },
})
const busy = ref(false)

// The token is shown once. It is held here until the dialog closes, then it is gone.
const token = ref('')
const tokenTitle = ref('')
const tokenOpen = computed({
  get: () => token.value !== '',
  set: (value: boolean) => {
    if (!value) token.value = ''
  },
})

function showToken(value: string, title: string) {
  tokenTitle.value = title
  token.value = value
}

async function setEnabled(runner: Runner, enabled: boolean) {
  try {
    await mutations.replaceRunner.mutateAsync({
      id: runner.id,
      runner: runnerBody({ ...runnerValues(runner), enabled }),
    })
    notify.success(enabled ? t('runner.enable.done') : t('runner.disable.done'))
  } catch (error) {
    notify.failure(error)
  }
}

async function rotate(runner: Runner) {
  busy.value = true
  try {
    const result = await mutations.rotateToken(runner.id)
    showToken(result.token, t('runner.rotate.tokenTitle', { name: runner.name }))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

const startCommand = computed(() => `runner run --server ${$settings.api_url} --token-file /path/to/token`)
</script>

<template>
  <ViewFrame
    :title="t('nav.runners')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('runners.empty.title')"
    :empty-text="t('runners.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>

    <ul class="flex flex-col gap-2">
      <li v-for="runner in items" :key="runner.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent>
            <UiItemTitle>
              {{ runner.name }}
              <UiBadge :variant="variant(runner)">{{ stateLabel(runner) }}</UiBadge>
            </UiItemTitle>
            <UiItemDescription class="line-clamp-none">
              {{ t('runners.account', { account: runner.account }) }}
              <template v-if="runner.last_seen_at">
                · {{ t('runners.lastSeen', { time: format.relative(runner.last_seen_at) }) }}
              </template>
              <template v-if="runner.version">
                · {{ t('runner.version', { version: runner.version }) }}</template
              >
            </UiItemDescription>
            <p class="text-sm text-muted-foreground">
              {{
                t('runner.agentTypes', { types: (runner.agent_types ?? []).join(', ') || t('runner.none') })
              }}
              ·
              {{
                runner.capacity.length
                  ? runner.capacity
                      .map((item) => t('runner.capacityOf', { type: item.agent_type, slots: item.slots }))
                      .join(', ')
                  : t('runner.noCapacity')
              }}
            </p>
            <p v-if="runner.metrics" class="text-sm text-muted-foreground" data-testid="runner-metrics">
              {{ metricsLine(runner) }}
            </p>
            <p v-if="refusal(runner)" class="text-sm text-destructive" data-testid="runner-refused">
              {{
                t('runner.refused', {
                  time: format.dateTime(refusal(runner)?.until),
                  reason: refusal(runner)?.reason,
                })
              }}
            </p>
            <ul
              v-if="runner.problems.length"
              class="text-sm text-destructive"
              :aria-label="t('runner.problems')"
            >
              <li v-for="problem in runner.problems" :key="problem">{{ problem }}</li>
            </ul>
          </UiItemContent>
          <UiItemActions>
            <UiField orientation="horizontal" class="w-auto">
              <UiSwitch
                :id="`runner-enabled-${runner.id}`"
                :model-value="runner.enabled"
                @update:model-value="setEnabled(runner, $event === true)"
              />
              <UiFieldLabel :for="`runner-enabled-${runner.id}`">{{
                t('runner.field.enabled')
              }}</UiFieldLabel>
            </UiField>
            <UiButton v-if="runner.metrics" variant="outline" size="sm" @click="showingMetrics = runner">{{
              t('runner.metrics.button')
            }}</UiButton>
            <UiButton variant="outline" size="sm" @click="editing = runner">{{
              t('runner.edit.button')
            }}</UiButton>
            <UiButton variant="outline" size="sm" @click="rotating = runner">{{
              t('runner.rotate.button')
            }}</UiButton>
          </UiItemActions>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />

    <UiCard>
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('runner.start.title') }}</h2>
        <UiCardDescription>{{ t('runner.start.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent class="flex flex-col gap-3">
        <pre
          class="overflow-x-auto rounded-md bg-muted p-3 font-mono text-sm"
        ><code>{{ startCommand }}</code></pre>
        <p>
          <a
            :href="runnerGuideUrl($settings.docs_url)"
            target="_blank"
            rel="noopener noreferrer"
            class="text-sm text-primary underline underline-offset-4"
          >
            {{ t('runner.start.docs') }}
          </a>
        </p>
      </UiCardContent>
    </UiCard>

    <template #dialogs>
      <RunnerDialog v-model:open="creating" @created="showToken($event, t('runner.create.tokenTitle'))" />
      <RunnerMetricsDialog
        v-if="showingMetrics"
        :key="showingMetrics.id"
        v-model:open="metricsOpen"
        :runner="showingMetrics"
      />
      <RunnerDialog v-if="editing" :key="editing.id" v-model:open="editOpen" :runner="editing" />
      <ConfirmDialog
        v-model:open="rotateOpen"
        :title="t('runner.rotate.title', { name: rotating?.name ?? '' })"
        :description="t('runner.rotate.lost')"
        :confirm-label="t('runner.rotate.confirm')"
        :cancel-label="t('dialog.cancel')"
        :busy="busy"
        @confirm="rotating && rotate(rotating)"
      />
      <TokenDialog v-model:open="tokenOpen" :token="token" :title="tokenTitle" />
    </template>
  </ViewFrame>
</template>
