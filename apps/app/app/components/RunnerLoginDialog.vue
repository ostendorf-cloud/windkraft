<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Change the stored GitHub login. The token and the key live in this dialog only and are cleared
// when it closes. The dialog names the hosts the change goes to before it saves.
const props = defineProps<{
  stored: Schemas['RunnerLogin']
  hosts: Schemas['Host'][]
  hostsState: HostsRead
}>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const values = ref<LoginValues>(loginValues())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(
  open,
  (now) => {
    // Whatever the person typed does not stay after the dialog closes.
    values.value = loginValues(now ? props.stored : undefined)
    errors.value = {}
    failure.value = null
  },
  { immediate: true },
)

const sources = computed(() =>
  (['keep', 'generate', 'paste'] as const).map((value) => ({
    value,
    label: t(`settings.runnerLogin.keySource.${value}`),
  })),
)

async function submit() {
  if (busy.value) return
  // The Enter key submits too: nothing is saved before the dialog can name the hosts.
  if (props.hostsState !== 'ready') return
  failure.value = null
  errors.value = validateLogin(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  const change = loginBody(values.value, props.stored)
  if (Object.keys(change).length === 0) {
    open.value = false
    return
  }
  busy.value = true
  try {
    await mutations.updateRunnerLogin(change)
    notify.success(t('settings.runnerLogin.saved'))
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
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
    :title="t('settings.runnerLogin.dialog.title')"
    :description="t('settings.runnerLogin.dialog.description')"
    :submit-label="t('settings.runnerLogin.dialog.submit')"
    :busy="busy"
    :disabled="hostsState !== 'ready'"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <UiAlert
        v-if="hostsState !== 'ready'"
        :role="hostsState === 'failed' ? 'alert' : 'status'"
        :variant="hostsState === 'failed' ? 'destructive' : 'default'"
        data-testid="login-hosts-unknown"
      >
        <UiAlertDescription>{{ t(`settings.runnerLogin.hostsUnknown.${hostsState}`) }}</UiAlertDescription>
      </UiAlert>
      <UiAlert v-else-if="hosts.length > 0" role="note" data-testid="login-affected-hosts">
        <UiAlertDescription class="wrap-anywhere">
          {{ t('settings.runnerLogin.dialog.hosts', { hosts: hosts.map((h) => h.name).join(', ') }) }}
        </UiAlertDescription>
      </UiAlert>
      <TextField
        v-model="values.git_name"
        :label="t('settings.runnerLogin.field.git_name')"
        :error="errors.git_name"
        :maxlength="200"
      />
      <TextField
        v-model="values.git_email"
        :label="t('settings.runnerLogin.field.git_email')"
        :error="errors.git_email"
        :maxlength="200"
      />
      <TextField
        v-model="values.gh_token"
        type="password"
        :label="t('settings.runnerLogin.field.gh_token')"
        :hint="t('settings.runnerLogin.tokenAdvice')"
        :error="errors.gh_token"
        :maxlength="1000"
      />
      <SelectField
        v-model="values.key_source"
        :label="t('settings.runnerLogin.field.signing_key')"
        :options="sources"
        :error="errors.signing_key_source"
      />
      <TextAreaField
        v-if="values.key_source === 'paste'"
        v-model="values.signing_key"
        :label="t('settings.runnerLogin.privateKey')"
        :hint="t('settings.runnerLogin.privateKeyHint')"
        :error="errors.signing_key"
        :maxlength="16384"
        :rows="4"
        mono
      />
      <TextAreaField
        v-model="values.plugins"
        :label="t('settings.runnerLogin.plugins')"
        :hint="t('settings.runnerLogin.pluginsHint')"
        :error="errors.plugins"
        :rows="3"
        mono
      />
    </UiFieldGroup>
  </FormDialog>
</template>
