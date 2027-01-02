<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { askLevels, type Schemas } from '@windkraft/api-client'

// Create or edit a project: name, repository, default branch, workflow and the runners that may work on it.
const props = defineProps<{ project?: Schemas['Project'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const label = useEnumLabel()
const workflows = useWorkflowListQuery()
const runners = useRunnerListQuery()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function blank(): ProjectValues {
  return {
    name: props.project?.name ?? '',
    repository_url: props.project?.repository_url ?? '',
    default_branch: props.project?.default_branch ?? 'main',
    workflow_id: props.project?.workflow_id ?? defaultWorkflowId(workflows.items.value),
    runner_ids: [...(props.project?.runner_ids ?? [])],
    default_ask_level: props.project?.default_ask_level ?? 'everything',
    private: props.project?.private ?? false,
    require_signoff: props.project?.push_rule.require_signoff ?? false,
    require_signature: props.project?.push_rule.require_signature ?? false,
    blocked_paths: blockedPathText(props.project?.push_rule.blocked_paths ?? []),
  }
}

const values = ref<ProjectValues>(blank())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// Opening the dialog starts from the project as it is now.
watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = blank()
  errors.value = {}
  failure.value = null
})
// A workflow is chosen once the list is there, unless the person chose one.
watch(
  () => workflows.items.value.length,
  () => {
    if (!values.value.workflow_id) values.value.workflow_id = defaultWorkflowId(workflows.items.value)
  },
)

const workflowOptions = computed(() =>
  workflows.items.value.map((item) => ({ value: item.id, label: item.name })),
)
const askLevelOptions = computed(() =>
  askLevels.map((level) => ({ value: level, label: label('task.askLevel', level) })),
)
const everyRunner = computed(() => values.value.runner_ids.length === 0)

function toggle(id: string | null) {
  values.value.runner_ids = toggleRunner(values.value.runner_ids, id)
}

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = validateProject(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const body = projectBody(values.value)
    if (props.project) {
      await mutations.updateProject.mutateAsync({ id: props.project.id, changes: body })
      notify.success(t('project.edit.done'))
    } else {
      await mutations.createProject.mutateAsync(body)
      notify.success(t('project.create.done'))
    }
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    // The patterns are one field in the form. The server names one of them, for example `push_rule.blocked_paths`.
    for (const [field, key] of Object.entries(result.fields)) {
      if (field.startsWith('push_rule.blocked_paths')) errors.value.blocked_paths = key
    }
    // The runners are one field in the form. The server names one of them, for example `runner_ids[1]`.
    for (const [field, key] of Object.entries(result.fields)) {
      if (field.startsWith('runner_ids')) errors.value.runner_ids = key
    }
    failure.value = failureText(error, t)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="dialog"
    v-model:open="open"
    :title="project ? t('project.edit.title') : t('project.create.title')"
    :description="project ? t('project.edit.description') : t('project.create.description')"
    :submit-label="project ? t('project.edit.submit') : t('project.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="values.name"
        :label="t('project.field.name')"
        :error="errors.name"
        :maxlength="100"
        required
      />
      <TextField
        v-model="values.repository_url"
        :label="t('project.field.repository')"
        :hint="t('project.field.repositoryHint')"
        :error="errors.repository_url"
        :maxlength="300"
        required
      />
      <TextField
        v-model="values.default_branch"
        :label="t('project.field.branch')"
        :error="errors.default_branch"
        :maxlength="200"
        required
      />
      <SelectField
        v-model="values.workflow_id"
        :label="t('project.field.workflow')"
        :options="workflowOptions"
        :error="errors.workflow_id"
        required
      />
      <SelectField
        v-model="values.default_ask_level"
        :label="t('project.field.askLevel')"
        :hint="t('project.field.askLevelHint')"
        :options="askLevelOptions"
        :error="errors.default_ask_level"
      />
      <UiField orientation="horizontal">
        <UiCheckbox id="project-private" v-model="values.private" />
        <UiFieldContent>
          <UiFieldLabel for="project-private">{{ t('project.field.private') }}</UiFieldLabel>
          <UiFieldDescription>{{ t('project.field.privateHint') }}</UiFieldDescription>
        </UiFieldContent>
      </UiField>
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('project.field.pushRule') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('project.field.pushRuleHint') }}</UiFieldDescription>
        <UiFieldGroup class="gap-3">
          <UiField orientation="horizontal">
            <UiCheckbox id="project-require-signoff" v-model="values.require_signoff" />
            <UiFieldLabel for="project-require-signoff">{{ t('project.field.requireSignoff') }}</UiFieldLabel>
          </UiField>
          <UiField orientation="horizontal">
            <UiCheckbox id="project-require-signature" v-model="values.require_signature" />
            <UiFieldLabel for="project-require-signature">{{
              t('project.field.requireSignature')
            }}</UiFieldLabel>
          </UiField>
          <TextAreaField
            v-model="values.blocked_paths"
            :label="t('project.field.blockedPaths')"
            :hint="t('project.field.blockedPathsHint')"
            :error="errors.blocked_paths"
            :rows="4"
            mono
          />
        </UiFieldGroup>
      </UiFieldSet>
      <UiFieldSet :data-invalid="!!errors.runner_ids">
        <UiFieldLegend variant="label">{{ t('project.field.runners') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('project.field.runnersHint') }}</UiFieldDescription>
        <UiFieldGroup class="gap-3">
          <UiField orientation="horizontal">
            <UiCheckbox
              id="project-every-runner"
              :model-value="everyRunner"
              @update:model-value="toggle(null)"
            />
            <UiFieldLabel for="project-every-runner">{{ t('project.field.everyRunner') }}</UiFieldLabel>
          </UiField>
          <UiField v-for="runner in runners.items.value" :key="runner.id" orientation="horizontal">
            <UiCheckbox
              :id="`project-runner-${runner.id}`"
              :model-value="values.runner_ids.includes(runner.id)"
              @update:model-value="toggle(runner.id)"
            />
            <UiFieldLabel :for="`project-runner-${runner.id}`">{{ runner.name }}</UiFieldLabel>
          </UiField>
        </UiFieldGroup>
        <UiFieldError :errors="errors.runner_ids ? [t(errors.runner_ids)] : []" />
      </UiFieldSet>
    </UiFieldGroup>
  </FormDialog>
</template>
