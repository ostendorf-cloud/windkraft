<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// "New task": project, title, description, priority, and the choice to start in the backlog.
// The input stays when the request fails. Errors show next to their fields.
const { t } = useI18n()
const localePath = useLocalePath()
const createTask = useCreateTask()
const notify = useNotify()
const mutations = useTaskMutations()
const projects = useProjectListQuery(false)
const workflows = useWorkflowListQuery()

function blank(): TaskFormValues {
  const first = projects.items.value.at(0)
  return {
    project_id: first?.id ?? '',
    workflow_id: '',
    title: '',
    description: '',
    priority: 'normal',
    ask_level: first?.default_ask_level ?? 'everything',
    branch: '',
    backlog: false,
    target_release: '',
    blocked_by: [],
  }
}

const values = ref<TaskFormValues>(blank())
const releases = useReleaseListQuery(() => values.value.project_id || null)
const versions = computed(() => versionsOf(releases.items.value))
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const detail = ref<string>()
const busy = ref(false)

// On an error the focus goes to the first field that is wrong.
async function focusInvalid() {
  await nextTick()
  document.querySelector<HTMLElement>('#create-task-form [aria-invalid="true"]')?.focus()
}

// A project is preselected once the list is there, unless the person chose one.
watch(
  () => projects.items.value.length,
  () => {
    if (values.value.project_id) return
    const first = projects.items.value.at(0)
    values.value.project_id = first?.id ?? ''
    if (first) values.value.ask_level = first.default_ask_level
  },
)

// The level starts at the default of the project. The person can change it afterwards.
watch(
  () => values.value.project_id,
  (id) => {
    const project = projects.items.value.find((item) => item.id === id)
    if (project) values.value.ask_level = project.default_ask_level
  },
)

watch(createTask.open, (open) => {
  if (open) return
  errors.value = {}
  failure.value = null
})

async function submit() {
  if (busy.value) return
  failure.value = null
  detail.value = undefined
  errors.value = validateTaskForm(values.value, true)
  if (Object.keys(errors.value).length > 0) {
    await focusInvalid()
    return
  }
  busy.value = true
  try {
    const task = await mutations.create.mutateAsync(buildTaskCreate(values.value))
    createTask.open.value = false
    values.value = blank()
    // With a likely duplicate the message names it, and its button opens that task.
    const duplicate = task.likely_duplicate
    const shown = duplicate ?? task
    notify.success(
      duplicate
        ? t('task.create.duplicate', { number: task.number, duplicate: duplicate.number })
        : t('task.create.done', { number: task.number }),
      {
        label: duplicate
          ? t('task.create.openDuplicate', { number: duplicate.number })
          : t('task.create.open'),
        onClick: () => void navigateTo(localePath(`/tasks/${shown.id}`)),
      },
    )
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    failure.value = failureText(error, t)
    detail.value = dependencyDetail(error)
    await focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiDialog v-model:open="createTask.open.value">
    <CustomDialogContent :close-label="t('dialog.close')" class="max-h-dvh overflow-y-auto sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ t('task.create.title') }}</UiDialogTitle>
        <UiDialogDescription>{{ t('task.create.description') }}</UiDialogDescription>
      </UiDialogHeader>
      <form id="create-task-form" novalidate class="flex flex-col gap-4" @submit.prevent="submit">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <TaskFormFields
          v-model="values"
          id-prefix="create"
          :projects="projects.items.value"
          show-project
          show-priority
          show-backlog
          show-release
          :versions="versions"
          show-workflow
          :workflows="workflows.items.value"
          :errors="errors"
          :dependency-detail="detail"
        />
      </form>
      <CustomDialogFooter :close-label="t('dialog.cancel')">
        <PendingButton type="submit" form="create-task-form" :pending="busy">{{
          t('task.create.submit')
        }}</PendingButton>
      </CustomDialogFooter>
    </CustomDialogContent>
  </UiDialog>
</template>
