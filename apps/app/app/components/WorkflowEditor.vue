<script setup lang="ts">
import { CircleAlert, Download, Plus } from '@lucide/vue'
import { stepTypes, type Schemas } from '@windkraft/api-client'

// The editor of a workflow: an ordered list of steps that can be added, removed and reordered
// with buttons, and next to it the whole workflow as a read-only flow. Save replaces the workflow
// with the version that was read. A conflict keeps the unsaved state in view and offers to reload.
const props = defineProps<{
  workflow: Schemas['Workflow'] | null
  /** Reads the workflow again. The editor adopts the answer when the person asks to reload. */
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
const conflict = ref(false)
const outdated = ref(false)
const busy = ref(false)
const guard = useUnsavedGuard(dirty)

function adopt(workflow: Schemas['Workflow']) {
  draft.value = fromWorkflow(workflow)
  baseline.value = writeOf(workflow)
  version.value = workflow.version
  errors.value = { steps: {}, other: {} }
  failure.value = null
  conflict.value = false
  outdated.value = false
}

// The server's copy changed, for example by a live event. A clean editor follows it. An editor
// with unsaved changes keeps them and says so.
watch(
  () => props.workflow,
  (next) => {
    if (!next || next.version === version.value) return
    if (dirty.value) outdated.value = true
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
  void nextTick(() => document.querySelector<HTMLElement>(`#step-${item.uid} input`)?.focus())
}

function move(index: number, direction: -1 | 1) {
  const item = draft.value.steps[index]
  if (!item) return
  const to = index + direction
  draft.value.steps = moveStep(draft.value.steps, index, to)
  // The focus stays on the button of the step, so that it can move on with the keyboard.
  void nextTick(() => {
    const same = document.getElementById(`step-${item.uid}-${direction < 0 ? 'up' : 'down'}`)
    const other = document.getElementById(`step-${item.uid}-${direction < 0 ? 'down' : 'up'}`)
    const target = same && !(same as HTMLButtonElement).disabled ? same : other
    target?.focus()
  })
}

function remove(index: number) {
  draft.value.steps = removeStep(draft.value.steps, index)
}

function replace(index: number, item: EditorStep) {
  draft.value.steps = draft.value.steps.map((existing, position) => (position === index ? item : existing))
}

function rename(uid: number, key: string) {
  draft.value.steps = renameKey(draft.value.steps, uid, key)
}

async function save() {
  failure.value = null
  conflict.value = false
  errors.value = clientProblems(draft.value)
  if (hasErrors(errors.value)) {
    await nextTick()
    document.querySelector<HTMLElement>('[data-workflow-editor] [aria-invalid="true"]')?.focus()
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
    if (result.code === 'conflict') conflict.value = true
    else {
      failure.value = t(result.messageKey)
      errors.value = splitFieldErrors(result.fields)
      await nextTick()
      document.querySelector<HTMLElement>('[data-workflow-editor] [aria-invalid="true"]')?.focus()
    }
  } finally {
    busy.value = false
  }
}

async function reloadFromServer() {
  const latest = await props.reload?.()
  if (latest) {
    adopt(latest)
    notify.success(t('workflow.conflict.reloaded'))
  }
}

async function exportYaml() {
  if (!props.workflow) return
  try {
    const text = await mutations.exportWorkflow(props.workflow.id)
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([text], { type: 'application/yaml' }))
    link.href = url
    link.download = `${
      props.workflow.name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '') || 'workflow'
    }.yaml`
    link.click()
    URL.revokeObjectURL(url)
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <form novalidate data-workflow-editor class="flex flex-col gap-6" @submit.prevent="save">
    <UiAlert v-if="conflict" role="alert">
      <CircleAlert />
      <UiAlertTitle>{{ t('workflow.conflict.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ t('workflow.conflict.text') }}</p>
        <UiButton type="button" variant="outline" size="sm" class="mt-3" @click="reloadFromServer">
          {{ t('workflow.conflict.reload') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <UiAlert v-if="outdated && !conflict" role="status">
      <CircleAlert />
      <UiAlertDescription>{{ t('workflow.outdated') }}</UiAlertDescription>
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
        <UiButton v-if="workflow" type="button" variant="outline" @click="exportYaml">
          <Download />
          {{ t('workflow.export') }}
        </UiButton>
        <UiButton type="submit" :disabled="busy">{{ t('workflow.save.button') }}</UiButton>
      </div>
    </div>

    <div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <div class="flex min-w-0 flex-col gap-4">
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
          @move="move(index, $event)"
          @remove="remove(index)"
          @replace="replace(index, $event)"
          @rename="rename(item.uid, $event)"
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
        <WorkflowFlow :steps="draft.steps" />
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
  </form>
</template>
