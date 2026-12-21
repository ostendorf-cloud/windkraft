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
const { items: profiles } = useAgentProfileListQuery()

const values = ref<SetupValues>(setupValues())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

function preselected(type: Schemas['AgentType']): boolean {
  return profiles.value.some((p) => p.agent_type === type)
}

watch(
  open,
  (isOpen) => {
    // Whatever the person typed, a login or not, does not stay after the dialog closes.
    values.value = setupValues(
      isOpen ? { codex: preselected('codex'), antigravity: preselected('antigravity') } : {},
    )
    if (isOpen) values.value.runner_name = props.host.name
    errors.value = {}
    failure.value = null
  },
  { immediate: true },
)

async function submit() {
  failure.value = null
  errors.value = validateSetup(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    await mutations.startHostSetup(props.host.id, setupBody(values.value))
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
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="values.runner_name"
        :label="t('host.setup.runnerName')"
        :error="errors.runner_name"
        :maxlength="60"
        required
      />
      <TextAreaField
        v-model="values.repositories"
        :label="t('host.setup.repositories')"
        :hint="t('host.setup.repositoriesHint')"
        :error="errors.repositories"
        :rows="3"
        mono
        required
      />
      <TextField
        v-model="values.claude_slots"
        type="number"
        :label="t('host.setup.claudeSlots')"
        :hint="t('host.setup.claudeSlotsHint')"
        :error="errors.claude_slots"
        :min="1"
        :max="50"
        required
      />
      <UiField orientation="horizontal">
        <UiCheckbox id="setup-codex" v-model="values.codex" />
        <UiFieldLabel for="setup-codex">{{ t('host.setup.codex') }}</UiFieldLabel>
      </UiField>
      <UiField orientation="horizontal">
        <UiCheckbox id="setup-antigravity" v-model="values.antigravity" />
        <UiFieldLabel for="setup-antigravity">{{ t('host.setup.antigravity') }}</UiFieldLabel>
      </UiField>
      <p class="text-sm text-muted-foreground">{{ t('host.setup.agentsHint') }}</p>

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
      <TextAreaField
        v-model="values.claude_env"
        :label="t('host.setup.claudeEnv')"
        :hint="t('host.setup.envHint')"
        :error="errors.claude_env"
        :maxlength="8192"
        :rows="3"
        mono
      />
      <TextAreaField
        v-model="values.mise_env"
        :label="t('host.setup.miseEnv')"
        :hint="t('host.setup.miseEnvHint')"
        :error="errors.mise_env"
        :maxlength="8192"
        :rows="3"
        mono
      />
      <TextAreaField
        v-model="values.claude_settings"
        :label="t('host.setup.claudeSettings')"
        :hint="t('host.setup.jsonHint')"
        :error="errors.claude_settings"
        :maxlength="65536"
        :rows="3"
        mono
      />
      <TextAreaField
        v-model="values.claude_json"
        :label="t('host.setup.claudeJson')"
        :hint="t('host.setup.jsonHint')"
        :error="errors.claude_json"
        :maxlength="65536"
        :rows="3"
        mono
      />
      <TextAreaField
        v-model="values.plugins"
        :label="t('host.setup.plugins')"
        :hint="t('host.setup.pluginsHint')"
        :error="errors.plugins"
        :rows="3"
        mono
      />
    </UiFieldGroup>
  </FormDialog>
</template>
