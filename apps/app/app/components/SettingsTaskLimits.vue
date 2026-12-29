<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The default limits of every task. A task that reaches one stops before its next run and waits for a
// person. A task can set its own limits. Empty token fields inherit the shipped defaults.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))

const controls = ref<TokenFields>({})
const drafts = ref<LimitDrafts>(emptyLimitDrafts())
const errors = ref<Partial<Record<LimitField, string>>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    controls.value = tokenFields(value)
    drafts.value = limitDrafts(value.task_limits)
  },
  { immediate: true },
)

async function save() {
  if (!settings.data.value) return
  failure.value = null
  const result = limitsBody(drafts.value)
  errors.value = result.errors
  if (Object.keys(result.errors).length > 0) return
  busy.value = true
  try {
    const saved = await mutations.replaceSettings.mutateAsync({ ...controls.value, task_limits: result.body })
    controls.value = tokenFields(saved)
    drafts.value = limitDrafts(saved.task_limits)
    touched.value = false
    notify.success(t('settings.limits.done'))
  } catch (error) {
    failure.value = failureText(error, t)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <CustomSettingsCard :title="t('settings.limits.title')" :description="t('settings.limits.text')">
    <ViewState :status="status" :error="settings.error.value" shape="form" @retry="settings.refetch()">
      <form novalidate class="flex flex-col gap-4" @submit.prevent="save">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <TokenFieldsForm v-model="controls" @update:model-value="touched = true" />
        <TaskLimitFields v-model="drafts" :errors="errors" @update:model-value="touched = true" />
        <div>
          <UiButton type="submit" :disabled="busy">{{ t('settings.limits.save') }}</UiButton>
        </div>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
