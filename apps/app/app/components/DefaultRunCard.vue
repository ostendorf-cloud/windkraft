<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The default of the installation: what runs a step that names no run of its own. "No default" lets such a
// step take any signed-in account of any provider.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})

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
    choice.value = value.default_run ? choiceValues(value.default_run) : null
  },
  { immediate: true },
)

const none = computed({
  get: () => choice.value === null,
  set: (value: boolean) => {
    touched.value = true
    choice.value = value ? null : { provider: 'claude', account: '', model: '', thinking: '' }
  },
})

async function save() {
  if (busy.value) return
  if (!settings.data.value) return
  failure.value = null
  errors.value = choice.value ? validateChoice('default_run', choice.value, accounts.value) : {}
  if (Object.keys(errors.value).length > 0) return
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({
      default_run: choice.value ? choiceBody(choice.value) : null,
    })
    touched.value = false
    notify.success(t('providers.default.done'))
  } catch (error) {
    const result = describeFailure(error)
    failure.value = failureText(error, t)
    errors.value = Object.fromEntries(
      Object.entries(result.fields).map(([field, key]) => [
        field.replace(/^default_run\./, 'default_run.'),
        key,
      ]),
    )
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard data-testid="default-run">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('providers.default.title') }}</h2>
      <UiCardDescription>{{ t('providers.default.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <ViewState :status="status" :error="settings.error.value" shape="form" @retry="settings.refetch()">
        <form class="flex flex-col gap-4" novalidate @submit.prevent="save">
          <UiAlert v-if="failure" variant="destructive" role="alert">
            <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
          </UiAlert>
          <UiField orientation="horizontal">
            <UiSwitch id="default-run-none" v-model="none" :disabled="!settings.data.value" />
            <UiFieldContent>
              <UiFieldLabel for="default-run-none">{{ t('providers.default.none') }}</UiFieldLabel>
              <UiFieldDescription>{{ t('providers.default.noneHint') }}</UiFieldDescription>
            </UiFieldContent>
          </UiField>
          <RunChoiceFields
            v-if="choice"
            v-model="choice"
            prefix="default_run"
            :accounts="accounts"
            :known-models="knownModels"
            :thinking-levels="thinkingLevels"
            :errors="errors"
            @update:model-value="touched = true"
          />
          <div>
            <PendingButton type="submit" :pending="busy" :disabled="!settings.data.value">{{
              t('providers.default.save')
            }}</PendingButton>
          </div>
        </form>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
