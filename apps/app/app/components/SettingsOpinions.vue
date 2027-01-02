<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The models a person asks about a task when they pick no others. There is no default: a round costs
// several runs, so a person chooses the models.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const providers = useProviderAccountsQuery()

const models = ref<ChoiceValues[]>([])
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const touched = ref(false)

watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    models.value = (value.opinion_runs ?? []).map(choiceValues)
  },
  { immediate: true },
)

function change(value: ChoiceValues[]) {
  edit(
    models.value.length !== value.length || value.every((item, i) => item.model === models.value[i]?.model),
  )
  models.value = value
}

const { edit, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value) return
  if (!settings.data.value) return
  errors.value = validateModels('opinion_runs', models.value, providers.data.value?.items ?? [], true)
  if (Object.keys(errors.value).length > 0) return
  const body = { opinion_runs: models.value.map(choiceBody) }
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      await mutations.replaceSettings.mutateAsync(body)
      if (!current()) return
      touched.value = false
      notify.success(t('settings.opinions.done'))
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
  <CustomSettingsCard :title="t('settings.opinions.title')" :description="t('settings.opinions.text')">
    <UiCardDescription data-testid="opinions-auto">{{ t('settings.opinions.auto') }}</UiCardDescription>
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
        <ViewState v-if="models.length === 0" status="empty" :empty-text="t('settings.opinions.none')" />
        <OpinionModels
          :model-value="models"
          field="opinion_runs"
          :errors="errors"
          @update:model-value="change"
        />
        <PendingButton v-if="retryable" type="button" :pending="busy" @mousedown.prevent @click="retry">{{
          t('states.error.retry')
        }}</PendingButton>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
