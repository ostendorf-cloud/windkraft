<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { sourceKinds, type Schemas } from '@windkraft/api-client'

// Add or change a source: one GitHub repository or one Linear team, the project its tasks go to and the rule
// that starts a task by itself. The kind of an existing source does not change.
const props = defineProps<{ source?: Schemas['Source']; kinds: Schemas['SourceKind'][] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const projects = useProjectListQuery(false)
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function blank(): SourceValues {
  return props.source ? sourceValues(props.source) : blankSource(props.kinds[0] ?? 'github')
}

const values = ref<SourceValues>(blank())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = blank()
  errors.value = {}
  failure.value = null
})

const kindOptions = computed(() =>
  sourceKinds
    .filter((kind) => props.kinds.includes(kind) || kind === props.source?.kind)
    .map((kind) => ({ value: kind, label: t(`source.kind.${kind}`) })),
)
// A GitHub source finds its project by the repository, so the choice starts empty and says so.
const projectOptions = computed(() => [
  ...(values.value.kind === 'github' ? [{ value: '', label: t('source.field.projectByRepository') }] : []),
  ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
])

// The server compares repositories without their case.
function repositoryChanged(): boolean {
  const before = props.source?.repository
  return !!before && values.value.repository.trim().toLowerCase() !== before.toLowerCase()
}

async function submit() {
  failure.value = null
  errors.value = validateSource(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    if (props.source) {
      await mutations.updateSource.mutateAsync({ id: props.source.id, changes: sourceChanges(values.value) })
      notify.success(t('source.edit.done'))
    } else {
      await mutations.createSource.mutateAsync(sourceBody(values.value))
      notify.success(t('source.create.done'))
    }
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    // A GitHub source with items keeps its repository. Reloading does not help, so the field says why.
    if (result.code === 'conflict' && repositoryChanged()) {
      errors.value = { repository: 'source.edit.repositoryFixed' }
    } else {
      errors.value = result.fields
      failure.value = failureText(error, t)
    }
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
    :title="source ? t('source.edit.title') : t('source.create.title')"
    :description="source ? t('source.edit.description') : t('source.create.description')"
    :submit-label="source ? t('source.edit.submit') : t('source.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <SelectField
        v-if="!source"
        v-model="values.kind"
        :label="t('source.field.kind')"
        :options="kindOptions"
        :error="errors.kind"
        required
      />
      <TextField
        v-model="values.name"
        :label="t('source.field.name')"
        :error="errors.name"
        :maxlength="100"
        required
      />
      <TextField
        v-if="values.kind === 'github'"
        v-model="values.repository"
        :label="t('source.field.repository')"
        :hint="t('source.field.repositoryHint')"
        :error="errors.repository"
        :maxlength="200"
        mono
        required
      />
      <template v-else>
        <TextField
          v-model="values.team_id"
          :label="t('source.field.team')"
          :hint="t('source.field.teamHint')"
          :error="errors.team_id"
          :maxlength="100"
          mono
          required
        />
        <TextField
          v-model="values.linear_project_id"
          :label="t('source.field.linearProject')"
          :hint="t('source.field.linearProjectHint')"
          :error="errors.linear_project_id"
          :maxlength="100"
          mono
        />
      </template>
      <SelectField
        v-model="values.project_id"
        :label="t('source.field.project')"
        :hint="t('source.field.projectHint')"
        :options="projectOptions"
        :error="errors.project_id"
        :required="values.kind === 'linear'"
      />
      <TextAreaField
        v-model="values.start_labels"
        :label="t('source.field.labels')"
        :hint="t('source.field.labelsHint')"
        :error="errors.start_labels"
        :rows="2"
      />
      <TextAreaField
        v-model="values.start_authors"
        :label="t('source.field.authors')"
        :hint="
          values.kind === 'github' ? t('source.field.authorsHintGithub') : t('source.field.authorsHintLinear')
        "
        :error="errors.start_authors"
        :rows="2"
      />
      <UiField orientation="horizontal">
        <UiCheckbox id="source-enabled" v-model="values.enabled" />
        <UiFieldLabel for="source-enabled">{{ t('source.field.enabled') }}</UiFieldLabel>
      </UiField>
    </UiFieldGroup>
  </FormDialog>
</template>
