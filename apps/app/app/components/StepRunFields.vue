<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/vue'

// What runs one agent step: the run and up to three fallbacks that follow in order. Without a run the step
// takes the default of the installation. The errors come with the paths `run.*` and `fallbacks[n].*`.
defineProps<{ errors: FormErrors }>()
const values = defineModel<StepRunValues>({ required: true })

const { t } = useI18n()
const id = useId()
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})

function blank(): ChoiceValues {
  return { provider: 'claude', account: '', model: '', thinking: '' }
}
const useDefault = computed({
  get: () => values.value.run === null,
  set: (value: boolean) => {
    values.value = value
      ? { run: null, fallbacks: [] }
      : { ...values.value, run: values.value.run ?? blank() }
  },
})

function setRun(run: ChoiceValues) {
  values.value = { ...values.value, run }
}
function setFallbacks(fallbacks: ChoiceValues[]) {
  values.value = { ...values.value, fallbacks }
}
</script>

<template>
  <UiFieldGroup>
    <UiField orientation="horizontal">
      <UiSwitch :id="id" v-model="useDefault" />
      <UiFieldContent>
        <UiFieldLabel :for="id">{{ t('workflow.run.useDefault') }}</UiFieldLabel>
        <UiFieldDescription>{{ t('workflow.run.useDefaultHint') }}</UiFieldDescription>
      </UiFieldContent>
    </UiField>
    <template v-if="values.run">
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('workflow.run.run') }}</UiFieldLegend>
        <RunChoiceFields
          :model-value="values.run"
          prefix="run"
          :accounts="accounts"
          :known-models="knownModels"
          :thinking-levels="thinkingLevels"
          :errors="errors"
          @update:model-value="setRun($event!)"
        />
      </UiFieldSet>
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('workflow.run.fallbacks') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('workflow.run.fallbacksHint', { max: maxFallbacks }) }}</UiFieldDescription>
        <ol class="flex flex-col gap-4">
          <li
            v-for="(choice, index) in values.fallbacks"
            :key="index"
            class="flex flex-col gap-2 rounded-md border p-3"
          >
            <RunChoiceFields
              :model-value="choice"
              :prefix="`fallbacks[${index}]`"
              :accounts="accounts"
              :known-models="knownModels"
              :thinking-levels="thinkingLevels"
              :errors="errors"
              @update:model-value="
                setFallbacks(values.fallbacks.map((item, at) => (at === index ? $event! : item)))
              "
            />
            <div class="flex flex-wrap gap-2">
              <UiButton
                type="button"
                variant="outline"
                size="sm"
                :disabled="index === 0"
                @click="setFallbacks(moveEntry(values.fallbacks, index, -1))"
              >
                <ArrowUp />
                {{ t('workflow.run.moveUp') }}
              </UiButton>
              <UiButton
                type="button"
                variant="outline"
                size="sm"
                :disabled="index === values.fallbacks.length - 1"
                @click="setFallbacks(moveEntry(values.fallbacks, index, 1))"
              >
                <ArrowDown />
                {{ t('workflow.run.moveDown') }}
              </UiButton>
              <UiButton
                type="button"
                variant="ghost"
                size="sm"
                @click="setFallbacks(values.fallbacks.filter((_, at) => at !== index))"
              >
                <Trash2 />
                {{ t('workflow.run.removeFallback') }}
              </UiButton>
            </div>
          </li>
        </ol>
        <UiFieldError :errors="errors.fallbacks ? [t(errors.fallbacks)] : []" />
        <div>
          <UiButton
            type="button"
            variant="outline"
            size="sm"
            :disabled="values.fallbacks.length >= maxFallbacks"
            @click="setFallbacks([...values.fallbacks, blank()])"
          >
            <Plus />
            {{ t('workflow.run.addFallback') }}
          </UiButton>
        </div>
      </UiFieldSet>
    </template>
  </UiFieldGroup>
</template>
