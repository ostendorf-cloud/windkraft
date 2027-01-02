<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { suggestionTargets } from '@windkraft/api-client'

// The project that receives the suggestions of each target. "None" keeps them as comments only.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const projects = useProjectListQuery(false)
const archived = useProjectListQuery(true)

const choice = ref<Record<'tool' | 'prompt' | 'skill', string>>({ tool: '', prompt: '', skill: '' })
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    const projects = value.suggestion_projects
    choice.value = { tool: projects.tool ?? '', prompt: projects.prompt ?? '', skill: projects.skill ?? '' }
  },
  { immediate: true },
)

/** The options of one target. A project that is chosen and archived stays in the list, marked as archived. */
function optionsFor(target: 'tool' | 'prompt' | 'skill') {
  const current = choice.value[target]
  const list = options.value
  if (!current || list.some((option) => option.value === current)) return list
  const gone = archived.items.value.find((project) => project.id === current)
  return [
    ...list,
    {
      value: current,
      label: gone
        ? t('settings.suggestions.archivedProject', { name: gone.name })
        : t('settings.suggestions.unknownProject'),
    },
  ]
}

const options = computed(() => [
  { value: '', label: t('settings.suggestions.none') },
  ...projects.items.value.map((project) => ({ value: project.id, label: project.name })),
])

const { edit, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value) return
  errors.value = {}
  const body = settingsBody(choice.value)
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      await mutations.replaceSettings.mutateAsync(body)
      if (!current()) return
      touched.value = false
      notify.success(t('settings.suggestions.done'))
    } catch (error) {
      if (!latest()) return
      const result = describeFailure(error)
      failure.value = failureText(error, t)
      if (current()) errors.value = result.fields
    } finally {
      busy.value = false
    }
  }
})
</script>

<template>
  <CustomSettingsCard :title="t('settings.suggestions.title')" :description="t('settings.suggestions.text')">
    <ViewState :status="status" :error="settings.error.value" shape="form" @retry="settings.refetch()">
      <form
        novalidate
        class="flex flex-col gap-4"
        @submit.prevent="commit"
        @change="commitField"
        @keydown.enter="commitField"
      >
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <SelectField
          v-for="target in suggestionTargets"
          :key="target"
          v-model="choice[target]"
          setting
          :label="t(`settings.suggestions.target.${target}.label`)"
          :hint="t(`settings.suggestions.target.${target}.hint`)"
          :options="optionsFor(target)"
          :error="errors[`suggestion_projects.${target}`]"
          @update:model-value="edit(true)"
        />
        <PendingButton v-if="retryable" type="button" :pending="busy" @mousedown.prevent @click="retry">{{
          t('states.error.retry')
        }}</PendingButton>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
