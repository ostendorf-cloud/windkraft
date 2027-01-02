<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The default limits of every task. A task that reaches one stops before its next run and waits for a
// person. A task can set its own limits. Empty token fields inherit the shipped defaults.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))

const invalidTokens = ref(false)
const controls = ref<TokenFields>({})
const drafts = ref<LimitDrafts>(emptyLimitDrafts())
const errors = ref<Partial<Record<LimitField, string>>>({})
const tokenError = ref<string>()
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

const { edit, leave, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value || invalidTokens.value) return
  if (!settings.data.value) return
  const result = limitsBody(drafts.value)
  errors.value = result.errors
  tokenError.value = tokenDefaultProblem(controls.value)
  if (tokenError.value) return
  if (Object.keys(result.errors).length > 0) return
  const body = { ...controls.value, task_limits: result.body }
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      const saved = await mutations.replaceSettings.mutateAsync(body)
      if (!current()) return
      controls.value = tokenFields(saved)
      drafts.value = limitDrafts(saved.task_limits)
      touched.value = false
      notify.success(t('settings.limits.done'))
    } catch (error) {
      if (!latest()) return
      failure.value = failureText(error, t)
    } finally {
      busy.value = false
    }
  }
})

function editTokens(fields: TokenFields, invalid: boolean) {
  edit()
  controls.value = fields
  invalidTokens.value = invalid
}
</script>

<template>
  <CustomSettingsCard :title="t('settings.limits.title')" :description="t('settings.limits.text')">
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
        <p v-if="tokenError" role="alert" class="text-sm text-destructive">{{ t(tokenError) }}</p>
        <TokenFieldsForm :fields="controls" @edit="editTokens" @focusout="leave" />
        <TaskLimitFields v-model="drafts" :errors="errors" @update:model-value="edit()" />
        <PendingButton
          v-if="retryable"
          type="button"
          :pending="busy"
          :disabled="invalidTokens"
          @mousedown.prevent
          @click="retry"
          >{{ t('states.error.retry') }}</PendingButton
        >
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
