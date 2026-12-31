<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { agentTypes, type Schemas } from '@windkraft/api-client'

// One choice of what runs a step: the provider, an account of it or any account, and a model or the default
// one. The model is free text with the known names as suggestions, because the programs get new models
// faster than windkraft does. The errors come with the path of this choice as their prefix.
const props = defineProps<{
  compact?: boolean
  prefix: string
  accounts: readonly Schemas['ProviderAccount'][]
  knownModels: Record<string, string[]>
  thinkingLevels: ThinkingLevels
  errors: FormErrors
}>()
const model = defineModel<ChoiceValues>({ required: true })

const { t } = useI18n()
const listId = useId()
const modelId = useId()

const providerOptions = agentTypes.map((type) => ({ value: type, label: t(`providers.name.${type}`) }))
const provider = computed({
  get: () => model.value.provider,
  set: (value: string) => {
    const next = value as Schemas['AgentType']
    // An account of another family does not fit the new provider.
    const keeps = accountsFor(next, props.accounts).some((account) => account.name === model.value.account)
    model.value = {
      ...model.value,
      provider: next,
      account: keeps ? model.value.account : '',
      thinking: thinkingAfterProvider(props.thinkingLevels, next, model.value.thinking),
    }
  },
})
const account = computed({
  get: () => model.value.account,
  set: (value: string) => {
    model.value = { ...model.value, account: value }
  },
})
const accountOptions = computed(() => [
  { value: '', label: t('runChoice.anyAccount') },
  ...accountsFor(model.value.provider, props.accounts).map((item) => ({
    value: item.name,
    label: item.name,
  })),
])
const suggestions = computed(() => props.knownModels[model.value.provider] ?? [])
const levels = computed(() => levelsOf(props.thinkingLevels, model.value.provider))
const thinkingOptions = computed(() => [
  { value: '', label: t('runChoice.thinking.default') },
  ...levels.value.map((level) => ({ value: level, label: t(`runChoice.thinking.${level}`) })),
])
const thinking = computed({
  get: () => model.value.thinking,
  set: (value: string) => {
    model.value = { ...model.value, thinking: value as ChoiceValues['thinking'] }
  },
})
const modelError = computed(() => props.errors[`${props.prefix}.model`])
</script>

<template>
  <div class="grid grid-cols-1 gap-3 sm:grid-cols-2" :class="{ 'lg:grid-cols-4': !compact }">
    <SelectField
      v-model="provider"
      :label="t('runChoice.provider')"
      :options="providerOptions"
      :error="errors[`${prefix}.provider`]"
    />
    <SelectField
      v-model="account"
      :label="t('runChoice.account')"
      :options="accountOptions"
      :error="errors[`${prefix}.account`]"
    />
    <UiField :data-invalid="!!modelError" class="min-w-0">
      <UiFieldLabel :for="modelId">{{ t('runChoice.model') }}</UiFieldLabel>
      <UiInput
        :id="modelId"
        :model-value="model.model"
        :list="listId"
        :maxlength="80"
        :placeholder="t('runChoice.defaultModel')"
        class="font-mono"
        autocomplete="off"
        :aria-invalid="!!modelError"
        @update:model-value="model = { ...model, model: String($event ?? '') }"
      />
      <datalist :id="listId">
        <option v-for="name in suggestions" :key="name" :value="name" />
      </datalist>
      <UiFieldError :errors="modelError ? [t(modelError)] : []" />
    </UiField>
    <SelectField
      v-if="levels.length > 0"
      v-model="thinking"
      :label="t('runChoice.thinking.label')"
      :options="thinkingOptions"
      :error="errors[`${prefix}.thinking`]"
    />
  </div>
</template>
