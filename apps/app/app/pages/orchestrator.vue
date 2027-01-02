<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { orchestratorEntryStates, orchestratorKeys } from '@windkraft/api-client'

// The orchestrator: what waits for a person first, then the log with its filters. The filters live
// in the URL.
const { t } = useI18n()
const label = useEnumLabel()
definePageMeta({ ownOrchestratorNotice: true })
const route = useRoute()
const router = useRouter()
const localePath = useLocalePath()
const settingsLink = useSettingsLink()
useHead({ title: () => t('orchestrator.name') })

const stateParam = useQueryParam('state')
const keyParam = useQueryParam('key')
// What is typed into the URL and is no value of the contract filters nothing.
const states = orchestratorEntryStates.filter((value) => value !== 'proposed')
const state = computed(() => states.find((value) => value === stateParam.value))
const key = computed(() => orchestratorKeys.find((value) => value === keyParam.value))

const stateModel = computed({
  get: () => state.value ?? '',
  set: (value: string) => (stateParam.value = value),
})
const keyModel = computed({
  get: () => key.value ?? '',
  set: (value: string) => (keyParam.value = value),
})
const stateOptions = computed(() => [
  { value: '', label: t('orchestrator.filter.allStates') },
  ...states.map((value) => ({ value, label: label('orchestrator.state', value) })),
])
const keyOptions = computed(() => [
  { value: '', label: t('orchestrator.filter.allKeys') },
  ...orchestratorKeys.map((value) => ({ value, label: label('orchestrator.key', value) })),
])

const orchestrator = useOrchestratorQuery()
const proposals = useOrchestratorLogQuery({ state: 'proposed' }, { all: true })
const log = useOrchestratorLogQuery(() => ({
  ...(state.value ? { state: state.value } : {}),
  ...(key.value ? { key: key.value } : {}),
}))
// Open proposals stand above the log, not in it a second time.
const entries = computed(() => log.items.value.filter((entry) => entry.state !== 'proposed'))

const filtered = computed(() => state.value !== undefined || key.value !== undefined)
const status = computed<ViewStatus>(() => {
  const queries = [proposals.query, log.query]
  if (queries.some((query) => query.status.value === 'pending')) return 'loading'
  if (log.items.value.length + proposals.items.value.length > 0 || filtered.value) return 'content'
  return queries.some((query) => query.status.value === 'error') ? 'error' : 'empty'
})
// Nothing to show is only the case when the log was read.
const logStatus = computed<ViewStatus>(() =>
  entries.value.length === 0 && log.query.status.value !== 'error' ? 'empty' : 'content',
)
function clearFilters() {
  void router.replace({ query: { ...route.query, state: undefined, key: undefined } })
}
const error = computed(() => proposals.query.error.value ?? log.query.error.value)
const off = computed(() => orchestrator.data.value?.mode === 'off')

function retry() {
  void proposals.query.refetch()
  void log.query.refetch()
}
</script>

<template>
  <ViewFrame
    :title="t('orchestrator.name')"
    :back="{ to: localePath('/inbox'), label: t('nav.inbox') }"
    :status="status"
    :error="error"
    :empty-title="t('orchestrator.empty.title')"
    :empty-text="off ? t('orchestrator.empty.off') : t('orchestrator.empty.on')"
    @retry="retry"
  >
    <template #filters>
      <FilterSelect v-model="stateModel" :label="t('orchestrator.filter.state')" :options="stateOptions" />
      <FilterSelect v-model="keyModel" :label="t('orchestrator.filter.key')" :options="keyOptions" />
    </template>
    <!-- This slot shows in every state of the view, also an empty log. -->
    <template #switch>
      <OrchestratorNotice />
    </template>
    <template #empty-action>
      <UiButton as-child>
        <NuxtLink :to="settingsLink('orchestrator')">{{ t('orchestrator.empty.action') }}</NuxtLink>
      </UiButton>
    </template>

    <div class="flex min-w-0 flex-col gap-6">
      <section
        v-if="proposals.items.value.length > 0"
        class="flex flex-col gap-3"
        :aria-label="t('orchestrator.proposals')"
      >
        <h2 class="text-sm font-semibold">{{ t('orchestrator.proposals') }}</h2>
        <OrchestratorEntries :entries="proposals.items.value" />
      </section>
      <section class="flex flex-col gap-3" :aria-label="t('orchestrator.log')">
        <h2 class="text-sm font-semibold">{{ t('orchestrator.log') }}</h2>
        <ViewState
          :status="logStatus"
          :empty-text="t(filtered ? 'orchestrator.noMatch' : 'orchestrator.noLog')"
        >
          <template v-if="filtered" #empty-action>
            <UiButton variant="outline" @click="clearFilters">{{ t('orchestrator.clearFilters') }}</UiButton>
          </template>
          <OrchestratorEntries :entries="entries" />
        </ViewState>
        <LoadMore
          :visible="log.query.hasNextPage.value"
          :loading="log.query.isLoading.value"
          @more="log.query.loadNextPage()"
        />
      </section>
    </div>
  </ViewFrame>
</template>
