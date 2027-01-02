<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// What runs one agent step and how long it may run. Both can be set on a built-in workflow as well. The
// workflow is replaced with this one step changed.
const props = defineProps<{ workflow: Schemas['Workflow']; stepKey: string }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])

const step = computed(() => props.workflow.steps.find((item) => item.key === props.stepKey))
const values = ref<StepRunValues>(stepRunValues(step.value?.agent))
const invalidTokens = ref(false)
const controls = ref(tokenFields(step.value?.agent))
const timeout = ref(String(step.value?.agent?.timeout_seconds ?? ''))
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  invalidTokens.value = false
  values.value = stepRunValues(step.value?.agent)
  controls.value = tokenFields(step.value?.agent)
  timeout.value = String(step.value?.agent?.timeout_seconds ?? '')
  errors.value = {}
  failure.value = null
})

function editTokens(fields: TokenFields, invalid: boolean) {
  controls.value = fields
  invalidTokens.value = invalid
}

/** The agent with what the form holds. A run choice the person did not touch stays as it is stored. */
function changed(agent: Schemas['AgentStep']): Schemas['AgentStep'] {
  const untouched = JSON.stringify(values.value) === JSON.stringify(stepRunValues(agent))
  const next = untouched ? agent : applyStepRun(agent, values.value)
  return { ...applyTimeLimit(next, timeout.value), ...controls.value }
}

async function submit() {
  if (busy.value) return
  const current = step.value
  if (!current?.agent) return
  failure.value = null
  errors.value = validateStepRun(values.value, accounts.value)
  const limit = timeout.value.trim()
  if (limit !== '' && !/^\d+$/.test(limit)) errors.value.timeout_seconds = 'errors.field.invalid_format'
  else if (limit !== '' && (Number(limit) < 60 || Number(limit) > 86400)) {
    errors.value.timeout_seconds = 'errors.field.out_of_range'
  }
  if (invalidTokens.value || Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const steps = props.workflow.steps.map((item) =>
      item.key === props.stepKey && item.agent ? { ...item, agent: changed(item.agent) } : item,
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
    failure.value = failureText(error, t)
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
    <TokenFieldsForm :fields="controls" :step-key="stepKey" @edit="editTokens" />
    <StepRunFields v-model="values" :errors="errors" />
    <TextField
      v-model="timeout"
      type="number"
      :label="t('workflow.agent.timeout')"
      :hint="t('workflow.agent.timeoutHint')"
      :error="errors.timeout_seconds"
      :min="60"
      :max="86400"
    />
  </FormDialog>
</template>
