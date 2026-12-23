<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, orchestratorEntryStates, orchestratorKeys, type Schemas } from '@windkraft/api-client'

// The orchestrator: what waits for a person first, then the log with its filters. The filters live
// in the URL.
const { t } = useI18n()
const label = useEnumLabel()
const notify = useNotify()
const localePath = useLocalePath()
const mutations = useOrchestratorMutations()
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
const error = computed(() => proposals.query.error.value ?? log.query.error.value)
const off = computed(() => orchestrator.data.value?.mode === 'off')

function retry() {
  void proposals.query.refetch()
  void log.query.refetch()
}

const busy = ref(false)

/** Sends a decision. A refusal of the server says why, and the list is read again. */
async function send(action: () => Promise<unknown>, done: string): Promise<string | null> {
  busy.value = true
  try {
    await action()
    notify.success(done)
    return null
  } catch (failure) {
    if (failure instanceof ApiError && failure.code === 'forbidden') return t('orchestrator.entry.never')
    return failureText(failure, t)
  } finally {
    busy.value = false
  }
}

type Entry = Schemas['OrchestratorLogEntry']

const accepting = ref<Entry | null>(null)
const acceptOpen = computed({
  get: () => accepting.value !== null,
  set: (value: boolean) => {
    if (!value) accepting.value = null
  },
})

async function perform(entry: Entry) {
  const failed = await send(() => mutations.accept.mutateAsync(entry.id), t('orchestrator.entry.accepted'))
  if (failed) notify.error(failed)
}

function accept(entry: Entry) {
  if (endingOperations.includes(entry.operation)) accepting.value = entry
  else void perform(entry)
}

function confirmAccept() {
  if (accepting.value) void perform(accepting.value)
}

// Declining and taking back share a dialog with a comment.
const dialog = ref<{ entry: Entry; kind: 'decline' | 'takeBack' } | null>(null)
const comment = ref('')
const commentError = ref<string | undefined>()
const failure = ref<string | null>(null)
const form = ref<{ focusInvalid: () => void } | null>(null)
const dialogOpen = computed({
  get: () => dialog.value !== null,
  set: (value: boolean) => {
    if (!value) dialog.value = null
  },
})

function open(entry: Entry, kind: 'decline' | 'takeBack') {
  comment.value = ''
  commentError.value = undefined
  failure.value = null
  dialog.value = { entry, kind }
}

async function submit() {
  const current = dialog.value
  if (!current) return
  const takeBack = current.entry.take_back
  commentError.value = undefined
  if (current.kind === 'takeBack' && takeBack.comment_required && comment.value.trim() === '') {
    commentError.value = 'errors.field.required'
    form.value?.focusInvalid()
    return
  }
  failure.value = await send(
    () =>
      current.kind === 'decline'
        ? mutations.decline.mutateAsync({ id: current.entry.id, comment: comment.value.trim() })
        : mutations.takeBack.mutateAsync({
            id: current.entry.id,
            comment: comment.value.trim(),
            confirm: takeBack.confirm_required,
          }),
    current.kind === 'decline' ? t('orchestrator.entry.declined') : t('orchestrator.entry.takenBack'),
  )
  if (!failure.value) dialog.value = null
}

const description = computed(() => {
  const current = dialog.value
  if (!current) return ''
  if (current.kind === 'decline') return t('orchestrator.decline.text')
  const { operation } = current.entry
  if (current.entry.take_back.confirm_required) return t('orchestrator.takeBack.startedTask')
  if (current.entry.take_back.comment_required) return t('orchestrator.takeBack.step')
  if (operation === 'createTask') return t('orchestrator.takeBack.createdTask')
  if (operation === 'cancelTask' || operation === 'respondToTask')
    return t('orchestrator.takeBack.canceledTask')
  return t('orchestrator.takeBack.values')
})
</script>

<template>
  <ViewFrame
    :title="t('orchestrator.name')"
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
    <template #empty-action>
      <UiButton as-child>
        <NuxtLink :to="localePath('/settings')">{{ t('orchestrator.empty.action') }}</NuxtLink>
      </UiButton>
    </template>

    <div class="flex max-w-3xl min-w-0 flex-col gap-8">
      <section
        v-if="proposals.items.value.length > 0"
        class="flex flex-col gap-3"
        :aria-label="t('orchestrator.proposals')"
      >
        <h2 class="text-sm font-semibold">{{ t('orchestrator.proposals') }}</h2>
        <OrchestratorEntry
          v-for="entry in proposals.items.value"
          :key="entry.id"
          :entry="entry"
          :busy="busy"
          @accept="accept(entry)"
          @decline="open(entry, 'decline')"
        />
      </section>
      <section class="flex flex-col gap-3" :aria-label="t('orchestrator.log')">
        <h2 class="text-sm font-semibold">{{ t('orchestrator.log') }}</h2>
        <p v-if="entries.length === 0" class="text-sm text-muted-foreground">
          {{ filtered ? t('orchestrator.noMatch') : t('orchestrator.noLog') }}
        </p>
        <OrchestratorEntry
          v-for="entry in entries"
          :key="entry.id"
          :entry="entry"
          :busy="busy"
          @take-back="open(entry, 'takeBack')"
        />
        <LoadMore
          :visible="log.query.hasNextPage.value"
          :loading="log.query.isLoading.value"
          @more="log.query.loadNextPage()"
        />
      </section>
    </div>

    <template #dialogs>
      <ConfirmDialog
        v-model:open="acceptOpen"
        :title="t('orchestrator.accept.title')"
        :description="
          t('orchestrator.accept.text', {
            name: accepting?.task ? `#${accepting.task.number} ${accepting.task.title}` : '',
          })
        "
        :confirm-label="t('orchestrator.entry.accept')"
        :cancel-label="t('dialog.cancel')"
        :busy="busy"
        @confirm="confirmAccept"
      />
      <FormDialog
        ref="form"
        v-model:open="dialogOpen"
        :title="
          dialog?.kind === 'decline' ? t('orchestrator.decline.title') : t('orchestrator.takeBack.title')
        "
        :description="description"
        :submit-label="
          dialog?.kind === 'decline' ? t('orchestrator.entry.decline') : t('orchestrator.entry.takeBack')
        "
        :busy="busy"
        :failure="failure"
        @submit="submit"
      >
        <TextAreaField
          v-model="comment"
          :label="
            dialog?.entry.take_back.comment_required
              ? t('orchestrator.takeBack.comment')
              : t('orchestrator.decline.comment')
          "
          :error="commentError"
          :required="dialog?.kind === 'takeBack' && dialog.entry.take_back.comment_required"
          :maxlength="commentMaxLength"
        />
      </FormDialog>
    </template>
  </ViewFrame>
</template>
