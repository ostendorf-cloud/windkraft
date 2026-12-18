<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronsDownUp, ChevronsUpDown, CircleAlert, Download, Plus } from '@lucide/vue'
import { stepTypes, type Schemas } from '@windkraft/api-client'

// The editor of a workflow: an ordered list of steps that can be added, removed and reordered with
// buttons, and next to it the whole workflow as a read-only flow. Each step is one row until it is opened.
// Save replaces the workflow with the version that was read. When the server has a newer version, the
// person chooses: reload and drop the draft, or overwrite with the draft.
const props = defineProps<{
  workflow: Schemas['Workflow'] | null
  /** Reads the workflow again and returns it. */
  reload?: () => Promise<Schemas['Workflow'] | undefined>
}>()

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()
const profiles = useAgentProfileListQuery()

const draft = ref<EditorState>(props.workflow ? fromWorkflow(props.workflow) : emptyState())
const baseline = ref<Schemas['WorkflowWrite']>(
  props.workflow ? writeOf(props.workflow) : toWrite(emptyState()),
)
const version = ref(props.workflow?.version ?? 0)
const dirty = computed(() => isDirty(baseline.value, draft.value))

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
    if (!next || next.version === version.value) return
    if (dirty.value) stale.value ??= 'outdated'
    else adopt(next)
  },
)

const profileNames = computed(() => profiles.items.value.map((item) => item.name))
const typeToAdd = ref<string>('agent')
const typeOptions = computed(() =>
  stepTypes.map((type) => ({ value: type, label: label('workflows.stepType', type) })),
)

function addStep() {
  const item = newStep(typeToAdd.value as StepType, draft.value.steps, profileNames.value[0] ?? '')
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

/** A row of the flow list opens its step and moves the focus to it. */
function jump(uid: number) {
  setOpen(uid, true)
  void nextTick(() => {
    const header = document.getElementById(`step-${uid}-toggle`)
    header?.scrollIntoView({ block: 'center' })
    header?.focus()
  })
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
  failure.value = null
  stale.value = null
  errors.value = clientProblems(draft.value)
  if (hasErrors(errors.value)) {
    openFailed(errors.value)
    await focusFirstInvalid()
    return
  }
  busy.value = true
  try {
    if (props.workflow) {
      const saved = await mutations.replaceWorkflow.mutateAsync({
        id: props.workflow.id,
        workflow: { ...toWrite(draft.value), version: version.value },
      })
      adopt(saved)
      notify.success(t('workflow.save.done'))
    } else {
      const created = await mutations.createWorkflow.mutateAsync(toWrite(draft.value))
      adopt(created)
      notify.success(t('workflow.create.done'))
      await navigateTo(localePath(`/workflows/${created.id}`))
    }
  } catch (error) {
    const result = describeFailure(error)
    if (result.code === 'conflict') stale.value = 'conflict'
    else {
      failure.value = t(result.messageKey)
      errors.value = splitFieldErrors(result.fields)
      openFailed(errors.value)
      await focusFirstInvalid()
    }
  } finally {
    busy.value = false
  }
}

/** Drops the draft and takes the workflow as the server has it now. */
async function reloadFromServer() {
  const latest = await props.reload?.()
  if (latest) {
    adopt(latest)
    notify.success(t('workflow.conflict.reloaded'))
  }
}

/** Keeps the draft, takes the version the server has now and saves. */
async function overwrite() {
  const latest = await props.reload?.()
  if (!latest) return
  version.value = latest.version
  stale.value = null
  await save()
}

const exportHint = useId()
async function exportYaml() {
  if (!props.workflow) return
  try {
    const textBody = await mutations.exportWorkflow(props.workflow.id)
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([textBody], { type: 'application/yaml' }))
    link.href = url
    link.download = `${
      props.workflow.name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '') || 'workflow'
    }.yaml`
    link.click()
    // The download has started. The address of the file is not needed any more.
    setTimeout(() => URL.revokeObjectURL(url), 0)
  } catch (error) {
    notify.failure(error)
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
          <UiButton type="button" variant="outline" size="sm" :disabled="busy" @click="overwrite">
            {{ t('workflow.conflict.overwrite') }}
          </UiButton>
        </div>
      </UiAlertDescription>
    </UiAlert>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ failure }}</UiAlertDescription>
    </UiAlert>

    <div class="flex flex-wrap items-end justify-between gap-4">
      <div class="min-w-64 flex-1">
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
        <UiButton
          v-if="workflow"
          type="button"
          variant="outline"
          :disabled="dirty"
          :aria-describedby="dirty ? exportHint : undefined"
          @click="exportYaml"
        >
          <Download />
          {{ t('workflow.export') }}
        </UiButton>
        <UiButton type="submit" :disabled="busy">{{ t('workflow.save.button') }}</UiButton>
      </div>
    </div>
    <p v-if="workflow && dirty" :id="exportHint" class="-mt-4 text-sm text-muted-foreground">
      {{ t('workflow.exportSaved') }}
    </p>

    <div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <div class="flex min-w-0 flex-col gap-3">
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
          :profiles="profileNames"
          :errors="errors.steps[index] ?? {}"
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
      <aside class="xl:sticky xl:top-4">
        <WorkflowFlow :steps="draft.steps" @jump="jump" />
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
