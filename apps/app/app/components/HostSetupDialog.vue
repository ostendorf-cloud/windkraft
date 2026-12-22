<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Set up a host as a runner. The logins go to the server once and the server keeps none of them: the
// values live in this dialog only and are cleared when it closes.
const props = defineProps<{ host: Schemas['Host'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const values = ref<SetupValues>(setupValues())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// A host with a runner is set up again: its programs are preselected and keep their slots.
const runner = useRunnerQuery(() => (open.value ? (props.host.runner_id ?? null) : null))
const onRunner = computed<string[]>(() => runner.data.value?.capacity.map((c) => c.agent_type) ?? [])
// Before the runner is read, a submit would turn its programs off.
const waiting = computed(() => !!props.host.runner_id && !runner.data.value)

let preselected = false
watch(
  open,
  () => {
    // Whatever the person typed, a login or not, does not stay after the dialog closes.
    values.value = setupValues()
    errors.value = {}
    failure.value = null
    preselected = false
  },
  { immediate: true },
)
watch(
  [() => runner.data.value, open],
  () => {
    if (!open.value || preselected || !runner.data.value) return
    preselected = true
    for (const agent of setupAgents) values.value[agent] = onRunner.value.includes(agent)
  },
  { immediate: true },
)
watch(
  () => runner.error.value,
  (error) => {
    if (error) failure.value = t(describeFailure(error).messageKey)
  },
)

async function submit() {
  failure.value = null
  errors.value = validateSetup(values.value, onRunner.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    await mutations.startHostSetup(props.host.id, setupBody(values.value, onRunner.value))
    notify.success(t('host.setup.started'))
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = Object.fromEntries(Object.entries(result.fields).map(([k, v]) => [setupFieldName(k), v]))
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
    :title="t('host.setup.title', { name: host.name })"
    :description="t('host.setup.description')"
    :submit-label="t('host.setup.submit')"
    :busy="busy || waiting"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <p class="text-sm font-medium">{{ t('host.setup.agentsTitle') }}</p>
      <p class="text-sm text-muted-foreground">
        {{ host.runner_id ? t('host.setup.agentsHintAgain') : t('host.setup.agentsHint') }}
      </p>
      <template v-for="agent in setupAgents" :key="agent">
        <UiField orientation="horizontal">
          <UiCheckbox :id="`setup-${agent}`" v-model="values[agent]" />
          <UiFieldLabel :for="`setup-${agent}`">{{ t(`host.setup.agent.${agent}`) }}</UiFieldLabel>
        </UiField>
        <TextField
          v-if="slotsAsked(values, onRunner).includes(agent)"
          v-model="values[`${agent}_slots`]"
          type="number"
          :label="t('host.setup.slots', { agent: t(`host.setup.agent.${agent}`) })"
          :hint="t('host.setup.slotsHint')"
          :error="errors[`${agent}_slots`]"
          :min="1"
          :max="50"
          required
        />
      </template>

      <p class="text-sm font-medium">{{ t('host.setup.loginsTitle') }}</p>
      <p class="text-sm text-muted-foreground" data-testid="setup-logins-notice">
        {{ t('host.setup.loginsNotice') }}
      </p>
      <TextField v-model="values.git_name" :label="t('host.setup.gitName')" :maxlength="200" />
      <TextField v-model="values.git_email" :label="t('host.setup.gitEmail')" :maxlength="200" />
      <TextAreaField
        v-model="values.signing_key"
        :label="t('host.setup.signingKey')"
        :hint="t('host.setup.signingKeyHint')"
        :error="errors.signing_key"
        :maxlength="16384"
        :rows="4"
        mono
      />
      <TextField
        v-model="values.gh_token"
        type="password"
        :label="t('host.setup.ghToken')"
        :hint="t('host.setup.ghTokenHint')"
        :maxlength="1000"
      />
    </UiFieldGroup>
  </FormDialog>
</template>
