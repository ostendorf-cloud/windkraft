<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { priorities, type Schemas } from '@windkraft/api-client'

// "Create task" from the proposal of a finding. No project is preselected: the person says where the change
// belongs. The input stays when the request fails.
const props = defineProps<{ review: string; finding: Schemas['UsageReviewFinding'] | null }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()
const projects = useProjectListQuery(false)

const title = ref('')
const project = ref('')
const priority = ref<string>('normal')
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const dialog = useTemplateRef('dialog')

const open = computed({
  get: () => props.finding !== null,
  set: (value: boolean) => {
    if (!value) emit('close')
  },
})
watch(
  () => props.finding?.number,
  () => {
    title.value = props.finding?.proposal.title ?? ''
    project.value = ''
    priority.value = 'normal'
    errors.value = {}
    failure.value = null
  },
  { immediate: true },
)

const projectOptions = computed(() => [
  { value: '', label: t('usageReview.create.chooseProject') },
  ...projects.items.value.map((item) => ({ value: item.id, label: item.name })),
])
const priorityOptions = computed(() =>
  priorities.map((value) => ({ value, label: label('task.priority', value) })),
)

async function submit() {
  const finding = props.finding
  if (!finding) return
  failure.value = null
  errors.value = {
    ...(title.value.trim() === '' ? { title: 'errors.field.required' } : {}),
    ...(project.value === '' ? { project_id: 'errors.field.required' } : {}),
  }
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const task = await mutations.createUsageReviewTask.mutateAsync({
      review: props.review,
      number: finding.number,
      task: {
        project_id: project.value,
        title: title.value.trim(),
        priority: priority.value as Schemas['Priority'],
      },
    })
    emit('close')
    notify.success(t('usageReview.create.done', { number: task.number }), {
      label: t('task.create.open'),
      onClick: () => void navigateTo(localePath(`/tasks/${task.id}`)),
    })
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    failure.value = failureText(error, t)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="dialog"
    v-model:open="open"
    :title="t('usageReview.create.title')"
    :description="t('usageReview.create.text')"
    :submit-label="t('usageReview.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <TextField
      v-model="title"
      :label="t('usageReview.create.titleLabel')"
      :maxlength="200"
      :error="errors.title"
      required
    />
    <div class="flex min-w-0 flex-col gap-1 text-sm">
      <p class="font-medium">{{ t('usageReview.create.proposal') }}</p>
      <p class="whitespace-pre-wrap text-muted-foreground wrap-anywhere">{{ finding?.proposal.text }}</p>
    </div>
    <SelectField
      v-model="project"
      :label="t('usageReview.create.project')"
      :options="projectOptions"
      :error="errors.project_id"
      required
    />
    <SelectField
      v-model="priority"
      :label="t('usageReview.create.priority')"
      :options="priorityOptions"
      :error="errors.priority"
    />
  </FormDialog>
</template>
