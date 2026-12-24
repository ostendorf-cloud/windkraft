<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The models a person asks about a task when they pick no others. There is no default: a round costs
// several runs, so a person chooses the models.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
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
  touched.value = true
  models.value = value
}

async function save() {
  const current = settings.data.value
  if (!current) return
  failure.value = null
  errors.value = validateModels('opinion_runs', models.value, providers.data.value?.items ?? [], true)
  if (Object.keys(errors.value).length > 0) return
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({
      ...current,
      ...keepRuns(current),
      opinion_runs: models.value.map(choiceBody),
    })
    touched.value = false
    notify.success(t('settings.opinions.done'))
  } catch (error) {
    const result = describeFailure(error)
    failure.value = t(result.messageKey)
    errors.value = result.fields
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.opinions.title') }}</h2>
      <UiCardDescription>{{ t('settings.opinions.text') }}</UiCardDescription>
      <UiCardDescription data-testid="opinions-auto">{{ t('settings.opinions.auto') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <form class="flex flex-col gap-4" novalidate @submit.prevent="save">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <p v-if="settings.data.value && models.length === 0" class="text-sm text-muted-foreground">
          {{ t('settings.opinions.none') }}
        </p>
        <OpinionModels
          :model-value="models"
          field="opinion_runs"
          :errors="errors"
          @update:model-value="change"
        />
        <div>
          <UiButton type="submit" :disabled="busy || !settings.data.value">{{
            t('settings.opinions.save')
          }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
