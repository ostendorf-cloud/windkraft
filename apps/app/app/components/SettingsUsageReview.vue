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
  touched.value = true
  weekly.value = value
}
function setChoice(value: ChoiceValues | null) {
  touched.value = true
  choice.value = value
}

async function save() {
  if (!settings.data.value) return
  failure.value = null
  errors.value = choice.value ? validateChoice('usage_review.run', choice.value, accounts.value) : {}
  if (Object.keys(errors.value).length > 0) return
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({
      usage_review: { weekly: weekly.value, run: choice.value ? choiceBody(choice.value) : null },
    })
    touched.value = false
    notify.success(t('settings.usageReview.done'))
  } catch (error) {
    const result = describeFailure(error)
    failure.value = failureText(error, t)
    errors.value = result.fields
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard data-testid="settings-usage-review">
    <UiCardHeader class="pr-16">
      <h2 class="leading-none font-semibold">{{ t('settings.usageReview.title') }}</h2>
      <UiCardDescription>{{ t('settings.usageReview.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <ViewState :status="status" :error="settings.error.value" shape="form" @retry="settings.refetch()">
        <form class="flex flex-col gap-4" novalidate @submit.prevent="save">
          <UiAlert v-if="failure" variant="destructive" role="alert">
            <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
          </UiAlert>
          <div class="flex items-center gap-2">
            <UiSwitch :id="weeklyId" :model-value="weekly" @update:model-value="setWeekly(Boolean($event))" />
            <UiLabel :for="weeklyId">{{ t('settings.usageReview.weekly') }}</UiLabel>
          </div>
          <div class="flex items-center gap-2">
            <UiSwitch
              :id="ownId"
              :model-value="choice !== null"
              @update:model-value="
                setChoice($event ? { provider: 'claude', account: '', model: '', thinking: '' } : null)
              "
            />
            <UiLabel :for="ownId">{{ t('settings.usageReview.own') }}</UiLabel>
          </div>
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
          <div>
            <UiButton type="submit" :disabled="busy || !settings.data.value">{{
              t('settings.usageReview.save')
            }}</UiButton>
          </div>
        </form>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
