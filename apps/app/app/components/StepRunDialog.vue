<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What runs one agent step: the run and up to three fallbacks that follow in order. Without a run the step
// takes the default of the installation. The workflow is replaced with this one step changed.
const props = defineProps<{ workflow: Schemas['Workflow']; stepKey: string }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})

const step = computed(() => props.workflow.steps.find((item) => item.key === props.stepKey))
const values = ref<StepRunValues>(stepRunValues(step.value?.agent))
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = stepRunValues(step.value?.agent)
  errors.value = {}
  failure.value = null
})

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

async function submit() {
  const current = step.value
  if (!current?.agent) return
  failure.value = null
  errors.value = validateStepRun(values.value, accounts.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const steps = props.workflow.steps.map((item) =>
      item.key === props.stepKey && item.agent
        ? { ...item, agent: applyStepRun(item.agent, values.value) }
        : item,
    )
    await mutations.replaceWorkflow.mutateAsync({
      id: props.workflow.id,
      workflow: { name: props.workflow.name, version: props.workflow.version, steps },
    })
    notify.success(t('workflow.run.done'))
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = Object.fromEntries(
      Object.entries(result.fields).map(([field, key]) => [field.replace(/^steps\[\d+\]\.agent\./, ''), key]),
    )
    failure.value = t(result.messageKey)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="dialog"
    v-model:open="open"
    wide
    :title="t('workflow.run.title', { step: step?.name || stepKey })"
    :description="t('workflow.run.description')"
    :submit-label="t('workflow.run.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <UiField orientation="horizontal">
        <UiSwitch id="step-run-default" v-model="useDefault" />
        <UiFieldContent>
          <UiFieldLabel for="step-run-default">{{ t('workflow.run.useDefault') }}</UiFieldLabel>
          <UiFieldDescription>{{ t('workflow.run.useDefaultHint') }}</UiFieldDescription>
        </UiFieldContent>
      </UiField>
      <template v-if="values.run">
        <UiFieldSet>
          <UiFieldLegend variant="label">{{ t('workflow.run.run') }}</UiFieldLegend>
          <RunChoiceFields
            v-model="values.run"
            prefix="run"
            :accounts="accounts"
            :known-models="knownModels"
            :thinking-levels="thinkingLevels"
            :errors="errors"
          />
        </UiFieldSet>
        <UiFieldSet>
          <UiFieldLegend variant="label">{{ t('workflow.run.fallbacks') }}</UiFieldLegend>
          <UiFieldDescription>{{
            t('workflow.run.fallbacksHint', { max: maxFallbacks })
          }}</UiFieldDescription>
          <ol class="flex flex-col gap-4">
            <li
              v-for="(_, index) in values.fallbacks"
              :key="index"
              class="flex flex-col gap-2 rounded-md border p-3"
            >
              <RunChoiceFields
                v-model="values.fallbacks[index]!"
                :prefix="`fallbacks[${index}]`"
                :accounts="accounts"
                :known-models="knownModels"
                :thinking-levels="thinkingLevels"
                :errors="errors"
              />
              <div class="flex flex-wrap gap-2">
                <UiButton
                  type="button"
                  variant="outline"
                  size="sm"
                  :disabled="index === 0"
                  @click="values.fallbacks = moveEntry(values.fallbacks, index, -1)"
                >
                  <ArrowUp />
                  {{ t('workflow.run.moveUp') }}
                </UiButton>
                <UiButton
                  type="button"
                  variant="outline"
                  size="sm"
                  :disabled="index === values.fallbacks.length - 1"
                  @click="values.fallbacks = moveEntry(values.fallbacks, index, 1)"
                >
                  <ArrowDown />
                  {{ t('workflow.run.moveDown') }}
                </UiButton>
                <UiButton type="button" variant="ghost" size="sm" @click="values.fallbacks.splice(index, 1)">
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
              @click="values.fallbacks.push(blank())"
            >
              <Plus />
              {{ t('workflow.run.addFallback') }}
            </UiButton>
          </div>
        </UiFieldSet>
      </template>
    </UiFieldGroup>
  </FormDialog>
</template>
