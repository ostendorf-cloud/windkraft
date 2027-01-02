<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The weekly usage review: off until a person switches it on, and what it runs on.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const weeklyId = useId()
const ownId = useId()

const weekly = ref(false)
const choice = ref<ChoiceValues | null>(null)
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
// The form follows the server until the person changes something.
const touched = ref(false)

watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    weekly.value = value.usage_review?.weekly ?? false
    const run = value.usage_review?.run
    choice.value = run ? choiceValues(run) : null
  },
  { immediate: true },
)

function setWeekly(value: boolean) {
  edit(true)
  weekly.value = value
}
function setChoice(value: ChoiceValues | null) {
  edit(!value || !choice.value || value.model === choice.value.model)
  choice.value = value
}

const { edit, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value) return
  if (!settings.data.value) return
  errors.value = choice.value ? validateChoice('usage_review.run', choice.value, accounts.value) : {}
  if (Object.keys(errors.value).length > 0) return
  const body = {
    usage_review: { weekly: weekly.value, run: choice.value ? choiceBody(choice.value) : null },
  }
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      await mutations.replaceSettings.mutateAsync(body)
      if (!current()) return
      touched.value = false
      notify.success(t('settings.usageReview.done'))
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
  <CustomSettingsCard
    data-testid="settings-usage-review"
    :title="t('settings.usageReview.title')"
    :description="t('settings.usageReview.text')"
  >
    <ViewState :status="status" :error="settings.error.value" shape="form" @retry="settings.refetch()">
      <form
        class="flex flex-col gap-4"
        novalidate
        @submit.prevent="commit"
        @change="commitField"
        @keydown.enter="commitField"
      >
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <CustomSettingsRow
          ><template #control>
            <UiSwitch
              :id="weeklyId"
              :model-value="weekly"
              @update:model-value="setWeekly(Boolean($event))"
            /> </template
          ><UiLabel :for="weeklyId">{{ t('settings.usageReview.weekly') }}</UiLabel>
        </CustomSettingsRow>
        <CustomSettingsRow
          ><template #control>
            <UiSwitch
              :id="ownId"
              :model-value="choice !== null"
              @update:model-value="
                setChoice($event ? { provider: 'claude', account: '', model: '', thinking: '' } : null)
              "
            /> </template
          ><UiLabel :for="ownId">{{ t('settings.usageReview.own') }}</UiLabel>
        </CustomSettingsRow>
        <p v-if="choice === null" class="text-sm text-muted-foreground">
          {{ t('settings.usageReview.ownHint') }}
        </p>
        <RunChoiceFields
          v-else
          prefix="usage_review.run"
          :model-value="choice"
          :accounts="accounts"
          :known-models="providers.data.value?.known_models ?? {}"
          :thinking-levels="providers.data.value?.thinking_levels ?? {}"
          :errors="errors"
          @update:model-value="setChoice"
        />
        <PendingButton v-if="retryable" type="button" :pending="busy" @mousedown.prevent @click="retry">{{
          t('states.error.retry')
        }}</PendingButton>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
