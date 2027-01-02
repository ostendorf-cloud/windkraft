<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronsDownUp, ChevronsUpDown, CircleAlert, Plus } from '@lucide/vue'
import { ApiError, stepTypes, type Schemas } from '@windkraft/api-client'

// The editor of an own workflow: an ordered list of steps that can be added, removed and reordered with
// buttons, and next to it the whole workflow as a read-only flow. Each step is one row until it is opened.
// Save replaces the workflow with the version that was read. When the server has a newer version, the
// person chooses: reload and drop the draft, or overwrite with the draft.
const props = defineProps<{
  workflow: Schemas['Workflow']
  /** Reads the workflow again and returns it. */
  reload: () => Promise<Schemas['Workflow'] | undefined>
}>()

const { t } = useI18n()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useAdminMutations()
const providers = useProviderAccountsQuery()
const settings = useSettingsQuery()

const draft = ref<EditorState>(fromWorkflow(props.workflow))
const baseline = ref<Schemas['WorkflowWrite']>(writeOf(props.workflow))
const version = ref(props.workflow.version)
const dirty = computed(() => isDirty(baseline.value, draft.value))

const publicationErrors = ref<Record<string, string[]>>({})
const errors = ref<FieldErrors>({ steps: {}, other: {} })
const failure = ref<string | null>(null)
/** The server has a newer version. `conflict`: a save was refused. `outdated`: it changed while the person edited. */
const stale = ref<'conflict' | 'outdated' | null>(null)
const busy = ref(false)
const confirmReload = ref(false)
const guard = useUnsavedGuard(dirty)

// The steps that are open. At most one is, so that the page stays short: opening a step folds the others.
// "Expand all" lifts that until "Collapse all". A step with an error opens as well, with the others.
const opened = ref(new Set<number>())
const many = ref(false)
function setOpen(uid: number, value: boolean) {
  const next = many.value ? new Set(opened.value) : new Set<number>()
  if (value) next.add(uid)
  else next.delete(uid)
  opened.value = next
}
const allOpen = computed(
  () => draft.value.steps.length > 0 && draft.value.steps.every((item) => opened.value.has(item.uid)),
)

function adopt(workflow: Schemas['Workflow']) {
  draft.value = fromWorkflow(workflow)
  baseline.value = writeOf(workflow)
  version.value = workflow.version
  publicationErrors.value = {}
  errors.value = { steps: {}, other: {} }
  failure.value = null
  stale.value = null
  opened.value = new Set()
  many.value = false
}

// The server's copy changed, for example by a live event. A clean editor follows it. An editor
// with unsaved changes keeps them and offers the two choices.
watch(
  () => props.workflow,
  (next) => {
    if (next.version === version.value) return
    if (dirty.value) stale.value ??= 'outdated'
    else adopt(next)
  },
)

/** The steps as they would be saved now, for the flow next to the forms. */
const preview = computed(() => toWrite(draft.value).steps)
const typeToAdd = ref<string>('agent')
const typeOptions = computed(() =>
  stepTypes.map((type) => ({ value: type, label: label('workflows.stepType', type) })),
)

function addStep() {
  const item = newStep(typeToAdd.value as StepType, draft.value.steps)
  draft.value.steps = [...draft.value.steps, item]
  setOpen(item.uid, true)
  void nextTick(() => document.querySelector<HTMLElement>(`#step-${item.uid} input`)?.focus())
}

function move(index: number, direction: -1 | 1) {
  const item = draft.value.steps[index]
  if (!item) return
  draft.value.steps = moveStep(draft.value.steps, index, index + direction)
  // The focus stays on the button of the step, so that it can move on with the keyboard.
  void nextTick(() => {
    const same = document.getElementById(`step-${item.uid}-${direction < 0 ? 'up' : 'down'}`)
    const other = document.getElementById(`step-${item.uid}-${direction < 0 ? 'down' : 'up'}`)
    ;(same && !(same as HTMLButtonElement).disabled ? same : other)?.focus()
  })
}

function update(index: number, item: EditorStep) {
  draft.value.steps = draft.value.steps.map((existing, position) => (position === index ? item : existing))
}

function remove(index: number) {
  draft.value.steps = removeStep(draft.value.steps, index)
}

function setAll(value: boolean) {
  many.value = value
  opened.value = value ? new Set(draft.value.steps.map((item) => item.uid)) : new Set()
}

function openFailed(found: FieldErrors) {
  const failed = new Set(opened.value)
  for (const index of Object.keys(found.steps)) {
    const item = draft.value.steps[Number(index)]
    if (item) failed.add(item.uid)
  }
  opened.value = failed
}

async function focusFirstInvalid() {
  await nextTick()
  document.querySelector<HTMLElement>('[data-workflow-editor] [aria-invalid="true"]')?.focus()
}

async function save() {
  if (busy.value) return
  stale.value = null
  await send()
}

async function send() {
  failure.value = null
  publicationErrors.value = {}
  errors.value = clientProblems(draft.value, providers.data.value?.items ?? [])
  if (hasErrors(errors.value)) {
    openFailed(errors.value)
    await focusFirstInvalid()
    return
  }
  busy.value = true
  try {
    const saved = await mutations.replaceWorkflow.mutateAsync({
      id: props.workflow.id,
      workflow: { ...toWrite(draft.value), version: version.value },
    })
    adopt(saved)
    notify.success(t('workflow.save.done', { revision: saved.revision }))
  } catch (error) {
    const result = describeFailure(error)
    if (result.code === 'conflict') stale.value = 'conflict'
    else {
      failure.value = failureText(error, t)
      errors.value = splitFieldErrors(result.fields)
      if (error instanceof ApiError) {
        for (const field of error.problem?.errors ?? []) {
          const index = /^steps\[(\d+)\]\.agent\.runner_publication$/.exec(field.field)?.[1]
          if (!index || !field.detail) continue
          const messages = (publicationErrors.value[index] ??= [])
          messages.push(publicationProblem(field.detail, t))
        }
      }
      openFailed(errors.value)
      await focusFirstInvalid()
    }
  } finally {
    busy.value = false
  }
}

/** Drops the draft and takes the workflow as the server has it now. */
async function reloadFromServer() {
  const latest = await props.reload()
  if (latest) {
    adopt(latest)
    notify.success(t('workflow.conflict.reloaded'))
  }
}

/** Keeps the draft, takes the version the server has now and saves. */
async function overwrite() {
  if (busy.value) return
  busy.value = true
  try {
    const latest = await props.reload()
    if (!latest) return
    version.value = latest.version
    // The choice stays until the server has the draft: a failed save keeps its button, and the focus on it.
    await send()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form novalidate data-workflow-editor class="flex flex-col gap-6" @submit.prevent="save">
    <UiAlert v-if="stale" role="alert">
      <CircleAlert />
      <UiAlertTitle>{{
        stale === 'conflict' ? t('workflow.conflict.title') : t('workflow.outdated.title')
      }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ stale === 'conflict' ? t('workflow.conflict.text') : t('workflow.outdated.text') }}</p>
        <div class="mt-3 flex flex-wrap gap-2">
          <UiButton type="button" variant="outline" size="sm" @click="confirmReload = true">
            {{ t('workflow.conflict.reload') }}
          </UiButton>
          <PendingButton type="button" variant="outline" size="sm" :pending="busy" @click="overwrite">
            {{ t('workflow.conflict.overwrite') }}
          </PendingButton>
        </div>
      </UiAlertDescription>
    </UiAlert>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
    </UiAlert>

    <div class="flex flex-wrap items-end justify-between gap-4">
      <div class="min-w-0 max-w-[720px] flex-1 basis-64">
        <TextField
          v-model="draft.name"
          :label="t('workflow.name')"
          :error="errors.name"
          :maxlength="100"
          required
        />
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <p v-if="dirty" class="text-sm text-muted-foreground" role="status">{{ t('workflow.unsaved') }}</p>
        <PendingButton type="submit" :pending="busy">{{ t('workflow.save.button') }}</PendingButton>
      </div>
    </div>
    <TextAreaField
      v-model="draft.rules"
      class="max-w-[720px]"
      :label="t('workflow.flow.rules')"
      :hint="t('workflow.rulesHint')"
      :error="errors.rules"
      :maxlength="20000"
      :rows="8"
      mono
      count
    />

    <div class="grid items-start gap-6 xl:grid-cols-[minmax(0,720px)_minmax(22rem,1fr)]">
      <div class="flex min-w-0 max-w-[720px] flex-col gap-3">
        <div v-if="draft.steps.length > 1" class="flex flex-wrap gap-2">
          <UiButton type="button" variant="outline" size="sm" :disabled="allOpen" @click="setAll(true)">
            <ChevronsUpDown />
            {{ t('workflow.step.expandAll') }}
          </UiButton>
          <UiButton
            type="button"
            variant="outline"
            size="sm"
            :disabled="opened.size === 0"
            @click="setAll(false)"
          >
            <ChevronsDownUp />
            {{ t('workflow.step.collapseAll') }}
          </UiButton>
        </div>
        <UiFieldError :errors="errors.other.steps ? [t(errors.other.steps)] : []" />
        <StepEditor
          v-for="(item, index) in draft.steps"
          :key="item.uid"
          :item="item"
          :index="index"
          :count="draft.steps.length"
          :steps="draft.steps"
          :errors="errors.steps[index] ?? {}"
          :publication-errors="publicationErrors[index]"
          :open="opened.has(item.uid)"
          @update="update(index, $event)"
          @move="move(index, $event)"
          @remove="remove(index)"
          @toggle="setOpen(item.uid, !opened.has(item.uid))"
        />
        <div class="flex flex-wrap items-end gap-3">
          <SelectField v-model="typeToAdd" :label="t('workflow.step.addType')" :options="typeOptions" />
          <UiButton type="button" variant="outline" @click="addStep">
            <Plus />
            {{ t('workflow.step.add') }}
          </UiButton>
        </div>
      </div>
      <aside class="min-w-0 xl:sticky xl:top-4 xl:max-h-[calc(100dvh-2rem)] xl:overflow-y-auto">
        <WorkflowFlow
          :rules="draft.rules"
          :steps="preview"
          :default-run="settings.data.value?.default_run ?? null"
        />
      </aside>
    </div>

    <ConfirmDialog
      v-model:open="guard.open.value"
      :title="t('workflow.leave.title')"
      :description="t('workflow.leave.lost')"
      :confirm-label="t('workflow.leave.confirm')"
      :cancel-label="t('workflow.leave.stay')"
      @confirm="guard.leave()"
      @update:open="(value: boolean) => !value && guard.stay()"
    />
    <ConfirmDialog
      v-model:open="confirmReload"
      :title="t('workflow.reload.title')"
      :description="t('workflow.reload.lost')"
      :confirm-label="t('workflow.reload.confirm')"
      :cancel-label="t('dialog.cancel')"
      @confirm="reloadFromServer"
    />
  </form>
</template>
