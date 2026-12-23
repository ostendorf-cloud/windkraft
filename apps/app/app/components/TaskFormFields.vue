<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { askLevels, priorities, type Schemas } from '@windkraft/api-client'

// The fields of a task, for "New task" and "Edit task". The parent owns the values, the
// errors per field and the request. The description is Markdown with a preview.
const props = defineProps<{
  idPrefix: string
  projects: Schemas['Project'][]
  /** The project is chosen only when a task is created. */
  showProject: boolean
  showPriority: boolean
  showBacklog: boolean
  /** The release is chosen only when a task is created. */
  showRelease?: boolean
  /** The versions of the chosen project. */
  versions?: string[]
  /** The workflow is chosen only when a task is created. */
  showWorkflow?: boolean
  workflows?: Schemas['Workflow'][]
  /** The description cannot change while a person has to approve it. */
  descriptionLocked?: boolean
  /** Why the name of the branch cannot change: it is on the remote, or a run uses it. */
  branchLock?: 'pushed' | 'run'

  /** The task that is edited: it cannot wait for itself. */
  taskId?: string
  /** What the server names with a refused dependency, such as the path of a cycle. */
  dependencyDetail?: string
  /** Message key per field path. */
  errors: Record<string, string>
}>()

const values = defineModel<TaskFormValues>({ required: true })
const { t } = useI18n()
const label = useEnumLabel()

// The empty choice names the workflow the task gets through its project.
const projectWorkflow = computed(() => {
  const project = props.projects.find((item) => item.id === values.value.project_id)
  return props.workflows?.find((item) => item.id === project?.workflow_id)?.name
})

const id = (name: string) => `${props.idPrefix}-${name}`
const message = (field: string) => (props.errors[field] ? t(props.errors[field]) : undefined)
const dependencyError = computed(() => {
  const text = message('blocked_by')
  return text && props.dependencyDetail ? `${text} ${props.dependencyDetail}` : text
})
</script>

<template>
  <UiFieldGroup>
    <UiField v-if="showProject" :data-invalid="!!errors.project_id">
      <UiFieldLabel :for="id('project')">{{ t('task.form.project') }}</UiFieldLabel>
      <UiNativeSelect
        :id="id('project')"
        v-model="values.project_id"
        class="w-full"
        aria-required="true"
        :aria-invalid="!!errors.project_id"
        :aria-describedby="errors.project_id ? id('project-error') : undefined"
      >
        <UiNativeSelectOption value="" disabled>{{ t('task.form.projectPlaceholder') }}</UiNativeSelectOption>
        <UiNativeSelectOption v-for="project in projects" :key="project.id" :value="project.id">
          {{ project.name }}
        </UiNativeSelectOption>
      </UiNativeSelect>
      <UiFieldError :id="id('project-error')" :errors="[message('project_id')]" />
    </UiField>

    <UiField v-if="showWorkflow" class="min-w-0" :data-invalid="!!errors.workflow_id">
      <UiFieldLabel :for="id('workflow')">{{ t('task.form.workflow') }}</UiFieldLabel>
      <UiNativeSelect
        :id="id('workflow')"
        v-model="values.workflow_id"
        class="w-full"
        :aria-invalid="!!errors.workflow_id"
        :aria-describedby="errors.workflow_id ? id('workflow-error') : undefined"
      >
        <UiNativeSelectOption value="">
          {{
            projectWorkflow
              ? t('task.form.workflowOfProjectNamed', { name: projectWorkflow })
              : t('task.form.workflowOfProject')
          }}
        </UiNativeSelectOption>
        <UiNativeSelectOption v-for="workflow in workflows" :key="workflow.id" :value="workflow.id">
          {{ workflow.name }}
        </UiNativeSelectOption>
      </UiNativeSelect>
      <UiFieldError :id="id('workflow-error')" :errors="[message('workflow_id')]" />
    </UiField>

    <UiField :data-invalid="!!errors.title">
      <UiFieldLabel :for="id('title')">{{ t('task.form.title') }}</UiFieldLabel>
      <UiInput
        :id="id('title')"
        v-model="values.title"
        maxlength="200"
        aria-required="true"
        autocomplete="off"
        :aria-invalid="!!errors.title"
        :aria-describedby="errors.title ? id('title-error') : undefined"
      />
      <UiFieldError :id="id('title-error')" :errors="[message('title')]" />
    </UiField>

    <UiField :data-invalid="!!errors.description" :data-disabled="descriptionLocked ? true : undefined">
      <UiFieldLabel :for="id('description')">{{ t('task.form.description') }}</UiFieldLabel>
      <UiTabs default-value="write" class="w-full">
        <UiTabsList>
          <UiTabsTrigger value="write">{{ t('task.form.write') }}</UiTabsTrigger>
          <UiTabsTrigger value="preview">{{ t('task.form.preview') }}</UiTabsTrigger>
        </UiTabsList>
        <UiTabsContent value="write">
          <UiTextarea
            :id="id('description')"
            v-model="values.description"
            rows="8"
            :maxlength="descriptionMaxLength"
            :disabled="descriptionLocked"
            :aria-invalid="!!errors.description"
            :aria-describedby="id('description-hint')"
          />
        </UiTabsContent>
        <UiTabsContent value="preview" class="min-h-32 rounded-md border p-3">
          <MarkdownText v-if="values.description.trim()" :source="values.description" />
          <p v-else class="text-sm text-muted-foreground">{{ t('task.form.previewEmpty') }}</p>
        </UiTabsContent>
      </UiTabs>
      <UiFieldDescription :id="id('description-hint')">{{
        descriptionLocked ? t('task.form.descriptionLockedHint') : t('task.form.markdownHint')
      }}</UiFieldDescription>
      <UiFieldError :errors="[message('description')]" />
    </UiField>

    <UiField v-if="showPriority">
      <UiFieldLabel :for="id('priority')">{{ t('task.form.priority') }}</UiFieldLabel>
      <UiNativeSelect :id="id('priority')" v-model="values.priority">
        <UiNativeSelectOption v-for="priority in priorities" :key="priority" :value="priority">
          {{ label('task.priority', priority) }}
        </UiNativeSelectOption>
      </UiNativeSelect>
    </UiField>

    <DependencyField
      :id="id('blocked-by')"
      v-model="values.blocked_by"
      :task-id="taskId"
      :error="dependencyError"
    />

    <ReleaseField
      v-if="showRelease"
      v-model="values.target_release"
      :label="t('task.form.release')"
      :versions="versions ?? []"
      :error="errors.target_release"
    />

    <UiField>
      <UiFieldLabel :for="id('ask-level')">{{ t('task.form.askLevel') }}</UiFieldLabel>
      <UiNativeSelect :id="id('ask-level')" v-model="values.ask_level">
        <UiNativeSelectOption v-for="level in askLevels" :key="level" :value="level">
          {{ label('task.askLevel', level) }}
        </UiNativeSelectOption>
      </UiNativeSelect>
      <UiFieldDescription>{{ t('task.form.askLevelHint') }}</UiFieldDescription>
    </UiField>

    <UiField :data-invalid="!!errors.branch" :data-disabled="branchLock ? true : undefined">
      <UiFieldLabel :for="id('branch')">{{ t('task.form.branch') }}</UiFieldLabel>
      <UiInput
        :id="id('branch')"
        v-model="values.branch"
        class="font-mono"
        :maxlength="taskBranchMaxLength"
        :disabled="!!branchLock"
        :placeholder="t('task.form.branchPlaceholder')"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-invalid="!!errors.branch"
        :aria-describedby="id('branch-hint')"
      />
      <UiFieldDescription :id="id('branch-hint')">
        {{
          branchLock === 'run'
            ? t('task.form.branchRunHint')
            : branchLock
              ? t('task.form.branchLockedHint')
              : t('task.form.branchHint')
        }}
      </UiFieldDescription>
      <UiFieldError :errors="[message('branch')]" />
    </UiField>

    <UiField v-if="showBacklog" orientation="horizontal">
      <UiCheckbox :id="id('backlog')" v-model="values.backlog" />
      <UiFieldContent>
        <UiFieldLabel :for="id('backlog')">{{ t('task.form.backlog') }}</UiFieldLabel>
        <UiFieldDescription>{{ t('task.form.backlogHint') }}</UiFieldDescription>
      </UiFieldContent>
    </UiField>
  </UiFieldGroup>
</template>
