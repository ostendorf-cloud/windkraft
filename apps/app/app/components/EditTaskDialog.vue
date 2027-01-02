<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// "Edit task": title, description, branch, dependencies and limits. The input stays when the request fails.
const props = defineProps<{ task: Schemas['Task'] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [task: Schemas['Task']] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const values = ref<TaskFormValues>(fromTask())
const limits = ref<LimitDrafts>(limitDrafts(props.task.limits))
const limitErrors = ref<Partial<Record<LimitField, string>>>({})
const settings = useSettingsQuery()

// A task without its own value uses the default of the settings: the hint names it.
const limitHints = computed(() => {
  const own = props.task.limits
  const def = settings.data.value?.task_limits
  if (!def) return {}
  const hint = (value: string | null) =>
    value === null ? t('limits.defaultNone') : t('limits.defaultValue', { value })
  return {
    cost: own?.cost_usd == null ? hint(def.cost_usd === null ? null : String(def.cost_usd)) : undefined,
    runs: own?.runs == null ? hint(def.runs === null ? null : String(def.runs)) : undefined,
    minutes:
      own?.run_seconds == null
        ? hint(def.run_seconds === null ? null : String(Math.round((def.run_seconds / 60) * 100) / 100))
        : undefined,
  }
})
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const detail = ref<string>()
const busy = ref(false)

// On an error the focus goes to the first field that is wrong.
async function focusInvalid() {
  await nextTick()
  document.querySelector<HTMLElement>('#edit-task-form [aria-invalid="true"]')?.focus()
}

function fromTask(): TaskFormValues {
  return {
    project_id: props.task.project_id,
    workflow_id: '',
    title: props.task.title,
    description: props.task.description,
    priority: props.task.priority,
    ask_level: props.task.ask_level,
    branch: props.task.branch,
    backlog: false,
    target_release: '',
    blocked_by: taskPicks(props.task.blocked_by),
  }
}

function snapshot() {
  return {
    id: props.task.id,
    form: fromTask(),
    blocked_by: props.task.blocked_by.map((link) => ({ ...link })),
    limits: limitDrafts(props.task.limits),
  }
}

let initial = snapshot()
let disposed = false
onBeforeUnmount(() => {
  disposed = true
})

// Opening the dialog starts from the task as it is now.
watch(open, (isOpen) => {
  if (!isOpen) return
  initial = snapshot()
  values.value = fromTask()
  limits.value = limitDrafts(props.task.limits)
  detail.value = undefined
  limitErrors.value = {}
  errors.value = {}
  failure.value = null
})

async function submit() {
  if (busy.value) return
  failure.value = null
  detail.value = undefined
  const session = initial
  const before = session.form
  const form = values.value
  const branch = branchChange({ ...props.task, branch: before.branch }, form.branch)
  errors.value = validateTaskForm({ ...form, branch: branch ?? '' }, false)
  const changedLimits =
    limits.value.tokens !== session.limits.tokens ||
    limits.value.cost !== session.limits.cost ||
    limits.value.runs !== session.limits.runs ||
    limits.value.minutes !== session.limits.minutes
  const parsed = changedLimits ? limitsBody(limits.value) : { body: undefined, errors: {} }
  limitErrors.value = parsed.errors
  if (Object.keys(errors.value).length > 0 || Object.keys(parsed.errors).length > 0) {
    await focusInvalid()
    return
  }
  busy.value = true
  try {
    const saved = await mutations.update.mutateAsync({
      id: session.id,
      changes: {
        title: form.title.trim() === before.title.trim() ? undefined : form.title.trim(),
        description:
          props.task.description_locked || form.description === before.description
            ? undefined
            : form.description,
        ask_level: form.ask_level === before.ask_level ? undefined : form.ask_level,
        branch,
        limits: parsed.body,
        blocked_by: dependencyChange(session, form.blocked_by),
      },
    })
    if (disposed || session !== initial) return
    emit('saved', saved)
    open.value = false
    notify.success(t('task.edit.done'))
  } catch (error) {
    if (disposed || session !== initial) return
    const result = describeFailure(error)
    errors.value = result.fields
    // A clash and a branch that is on the remote already are both a conflict on the branch.
    if (result.code === 'conflict' && branch !== undefined) {
      errors.value = { ...errors.value, branch: 'task.form.branchConflict' }
    }
    failure.value = failureText(error, t)
    detail.value = dependencyDetail(error)
    await focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiDialog v-model:open="open">
    <CustomDialogContent :close-label="t('dialog.close')" class="max-h-dvh overflow-y-auto sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ t('task.edit.title') }}</UiDialogTitle>
        <UiDialogDescription>{{ t('task.edit.description') }}</UiDialogDescription>
      </UiDialogHeader>
      <form id="edit-task-form" novalidate class="flex flex-col gap-4" @submit.prevent="submit">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <TaskFormFields
          v-model="values"
          id-prefix="edit"
          :projects="[]"
          :show-project="false"
          :show-priority="false"
          :show-backlog="false"
          :branch-lock="task.branch_pushed ? 'pushed' : task.current_run_id ? 'run' : undefined"
          :errors="errors"
          :task-id="task.id"
          :description-locked="task.description_locked"
          :dependency-detail="detail"
        />
        <fieldset class="flex flex-col gap-2">
          <legend class="text-sm font-medium">{{ t('limits.title') }}</legend>
          <p class="text-sm text-muted-foreground">{{ t('limits.taskText') }}</p>
          <TaskLimitFields v-model="limits" :errors="limitErrors" :hints="limitHints" />
        </fieldset>
      </form>
      <CustomDialogFooter :close-label="t('dialog.cancel')">
        <PendingButton type="submit" form="edit-task-form" :pending="busy">{{
          t('task.edit.submit')
        }}</PendingButton>
      </CustomDialogFooter>
    </CustomDialogContent>
  </UiDialog>
</template>
