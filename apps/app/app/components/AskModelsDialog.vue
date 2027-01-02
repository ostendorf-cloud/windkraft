<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// "Ask several models": the models of the round, preselected from the setting, and what the round costs in
// runs before it starts.
const props = defineProps<{ taskId: string }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const settingsLink = useSettingsLink()
const notify = useNotify()
const mutations = useTaskMutations()
const settings = useSettingsQuery()
const providers = useProviderAccountsQuery()

const models = ref<ChoiceValues[]>([])
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const form = ref<{ focusInvalid: () => void }>()
const runs = computed(() => opinionRuns(models.value.length))
const status = useViewState(settings, () => (settings.data.value ? 1 : 0))
const hasSetting = computed(() => (settings.data.value?.opinion_runs?.length ?? 0) > 0)

// Every opening starts from the setting. It fills the form once it is there.
const filled = ref(false)
watch(
  [open, () => settings.data.value],
  ([isOpen, value]) => {
    if (!isOpen) {
      filled.value = false
      return
    }
    if (filled.value || !value) return
    filled.value = true
    models.value = initialModels(value.opinion_runs)
    errors.value = {}
    failure.value = null
  },
  { immediate: true },
)

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = validateModels('models', models.value, providers.data.value?.items ?? [])
  if (Object.keys(errors.value).length > 0) {
    form.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    await mutations.askModels.mutateAsync({ taskId: props.taskId, models: models.value.map(choiceBody) })
    open.value = false
    notify.success(t('opinions.started'))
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
  <FormDialog
    ref="form"
    v-model:open="open"
    wide
    :title="t('opinions.ask')"
    :description="t('opinions.askText')"
    :submit-label="t('opinions.start')"
    :busy="busy"
    :disabled="!filled"
    :failure="failure"
    @submit="submit"
  >
    <ViewState
      :status="status"
      :error="status === 'error' ? settings.error.value : undefined"
      shape="form"
      @retry="settings.refetch()"
    >
      <p v-if="filled && !hasSetting" class="text-sm text-muted-foreground">
        {{ t('opinions.noSetting') }}
        <NuxtLink :to="settingsLink('opinions')" class="text-primary underline underline-offset-4">{{
          t('opinions.openSettings')
        }}</NuxtLink>
      </p>
      <OpinionModels v-model="models" field="models" :errors="errors" />
      <p
        v-if="models.length >= minOpinionModels"
        class="text-sm text-muted-foreground"
        data-testid="opinion-price"
      >
        {{ t('opinions.price', { models: models.length, runs: runs.runs, max: runs.max }) }}
      </p>
    </ViewState>
  </FormDialog>
</template>
