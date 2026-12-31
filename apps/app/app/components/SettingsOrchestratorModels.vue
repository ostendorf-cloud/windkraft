<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The two models of the built-in orchestrator and the most its turns may cost per day.
const props = defineProps<{ orchestrator: Schemas['Orchestrator'] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useOrchestratorMutations()
const settings = useSettingsQuery()
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})
const id = useId()

const stages = ['sort_run', 'decide_run'] as const
type Stage = (typeof stages)[number]

const choices = reactive<Record<Stage, ChoiceValues | null>>({ sort_run: null, decide_run: null })
const limit = ref('')
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => [props.orchestrator.sort_run, props.orchestrator.decide_run, props.orchestrator.daily_limit_usd],
  () => {
    if (touched.value) return
    for (const stage of stages) {
      const value = props.orchestrator[stage]
      choices[stage] = value ? choiceValues(value) : null
    }
    limit.value = props.orchestrator.daily_limit_usd?.toString() ?? ''
  },
  { immediate: true },
)

function changeChoice(stage: Stage, value: ChoiceValues) {
  edit(choices[stage]?.model === value.model)
  choices[stage] = value
}

function setOwn(stage: Stage, own: boolean) {
  edit(true)
  choices[stage] = own ? { provider: 'claude', account: '', model: '', thinking: '' } : null
}

const suggestion = computed(() => suggestedRuns(settings.data.value?.default_run))
function useSuggestion() {
  if (!suggestion.value) return
  edit(true)
  choices.sort_run = choiceValues(suggestion.value.sort)
  choices.decide_run = choiceValues(suggestion.value.decide)
}

const { edit, commitField, commit } = useSettingWrite(touched, async (current) => {
  if (!touched.value) return
  failure.value = null
  const found: FormErrors = {}
  for (const stage of stages) {
    const value = choices[stage]
    if (value) Object.assign(found, validateChoice(stage, value, accounts.value))
  }
  const amount = limit.value.trim() === '' ? null : Number(limit.value)
  if (amount !== null && !(amount > 0 && amount <= 1_000_000))
    found.daily_limit_usd = 'errors.field.out_of_range'
  errors.value = found
  if (Object.keys(found).length > 0) return
  busy.value = true
  try {
    await mutations.update.mutateAsync({
      sort_run: choices.sort_run ? choiceBody(choices.sort_run) : null,
      decide_run: choices.decide_run ? choiceBody(choices.decide_run) : null,
      daily_limit_usd: amount,
    })
    if (!current()) return
    touched.value = false
    notify.success(t('orchestrator.settings.saved'))
  } catch (error) {
    if (!current()) return
    const result = describeFailure(error)
    failure.value = failureText(error, t)
    errors.value = result.fields
  } finally {
    busy.value = false
  }
})
</script>

<template>
  <form
    class="flex flex-col gap-4"
    novalidate
    :aria-labelledby="`${id}-title`"
    @submit.prevent="commit"
    @change="commitField"
    @keydown.enter="commitField"
  >
    <h3 :id="`${id}-title`" class="text-sm font-semibold">{{ t('orchestrator.settings.models.title') }}</h3>
    <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.models.text') }}</p>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
    </UiAlert>
    <div v-if="suggestion" class="flex flex-wrap items-center gap-2">
      <p class="text-sm text-muted-foreground">
        {{
          t('orchestrator.settings.models.suggestion', {
            small: suggestion.sort.model ?? '',
            strong: suggestion.decide.model ?? '',
          })
        }}
      </p>
      <UiButton type="button" variant="outline" size="sm" @click="useSuggestion">
        {{ t('orchestrator.settings.models.useSuggestion') }}
      </UiButton>
    </div>
    <div
      v-for="stage in stages"
      :key="stage"
      class="flex flex-col gap-3 rounded-xl border p-4"
      data-layout-card
    >
      <CustomSettingsRow>
        <template #control>
          <UiSwitch
            :id="`${id}-${stage}`"
            :model-value="choices[stage] !== null"
            @update:model-value="setOwn(stage, $event)"
        /></template>
        <UiFieldContent>
          <UiFieldLabel :for="`${id}-${stage}`">{{
            t(`orchestrator.settings.models.${stage}`)
          }}</UiFieldLabel>
          <UiFieldDescription>{{ t(`orchestrator.settings.models.${stage}Hint`) }}</UiFieldDescription>
        </UiFieldContent>
      </CustomSettingsRow>
      <div v-if="choices[stage]" role="group" :aria-label="t(`orchestrator.settings.models.${stage}`)">
        <RunChoiceFields
          :model-value="choices[stage]!"
          :prefix="stage"
          :accounts="accounts"
          :known-models="knownModels"
          :thinking-levels="thinkingLevels"
          :errors="errors"
          @update:model-value="changeChoice(stage, $event)"
        />
      </div>
    </div>
    <TextField
      v-model="limit"
      class="max-w-64"
      type="number"
      :min="0"
      :label="t('orchestrator.settings.limit')"
      :hint="t('orchestrator.settings.limitHint')"
      :error="errors.daily_limit_usd"
      @update:model-value="edit()"
    />
    <UiButton v-if="failure" type="submit" :disabled="busy">{{ t('states.error.retry') }}</UiButton>
  </form>
</template>
