<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The project whose decision records bind every project.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const projects = useProjectListQuery(false)
const archived = useProjectListQuery(true)

const choice = ref('')
const error = ref<string | undefined>()
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    choice.value = value.decisions_project ?? ''
  },
  { immediate: true },
)

/** A project that is chosen and archived stays in the list, marked as archived. */
const options = computed(() => {
  const list = [
    { value: '', label: t('settings.decisions.none') },
    ...projects.items.value.map((project) => ({ value: project.id, label: project.name })),
  ]
  const current = choice.value
  if (!current || list.some((option) => option.value === current)) return list
  const gone = archived.items.value.find((project) => project.id === current)
  return [
    ...list,
    {
      value: current,
      label: gone ? t('settings.decisions.archived', { name: gone.name }) : t('settings.decisions.unknown'),
    },
  ]
})

const { edit, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value) return
  error.value = undefined
  const body = { decisions_project: choice.value || null }
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      // Only this field: the server keeps the others. `null` clears it.
      await mutations.replaceSettings.mutateAsync(body)
      if (!current()) return
      touched.value = false
      notify.success(t('settings.decisions.done'))
    } catch (cause) {
      if (!latest()) return
      const result = describeFailure(cause)
      failure.value = failureText(cause, t)
      if (current()) error.value = result.fields.decisions_project
    } finally {
      busy.value = false
    }
  }
})
</script>

<template>
  <CustomSettingsCard :title="t('settings.decisions.title')" :description="t('settings.decisions.text')">
    <ViewState
      :status="status"
      :error="settings.error.value"
      shape="form"
      :count="1"
      @retry="settings.refetch()"
    >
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
          v-model="choice"
          setting
          :label="t('settings.decisions.label')"
          :options="options"
          :error="error"
          @update:model-value="edit(true)"
        />
        <PendingButton v-if="retryable" type="button" :pending="busy" @mousedown.prevent @click="retry">{{
          t('states.error.retry')
        }}</PendingButton>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
