<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Set up a host as a runner. The git login comes from the store of the settings: the dialog says
// which one, and warns when the setup will lack one.
const props = defineProps<{ host: Schemas['Host'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const settingsLink = useSettingsLink()
const login = useRunnerLoginQuery()
const lacksLogin = computed(() => !!login.data.value && setupLacksLogin(login.data.value, props.host))
const storedFields = computed(() => {
  const stored = login.data.value
  return stored ? loginFields.filter((field) => loginHas(stored, field)) : []
})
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
// A host without a runner has nothing to read before the form.
const status = computed<ViewStatus>(() =>
  props.host.runner_id ? pickViewStatus(runner.status.value, runner.data.value ? 1 : 0) : 'content',
)
const loginStatus = useViewState(login, () => (login.data.value ? 1 : 0))

let preselected = false
watch(
  open,
  () => {
    // A dialog that opens again starts empty.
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

async function submit() {
  if (busy.value) return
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
    :title="t('host.setup.title', { name: host.name })"
    :description="t('host.setup.description')"
    :submit-label="t('host.setup.submit')"
    :busy="busy"
    :disabled="waiting"
    :failure="failure"
    @submit="submit"
  >
    <ViewState
      :status="status"
      :error="status === 'error' ? runner.error.value : undefined"
      shape="form"
      @retry="runner.refetch()"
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
        <ViewState
          :status="loginStatus"
          :error="loginStatus === 'error' ? login.error.value : undefined"
          shape="rows"
          :count="1"
          @retry="login.refetch()"
        >
          <p class="text-sm text-muted-foreground" data-testid="setup-logins-notice">
            {{
              storedFields.length > 0
                ? t('host.setup.loginsStored', {
                    fields: storedFields.map((f) => t(`settings.runnerLogin.field.${f}`)).join(', '),
                  })
                : t('host.setup.loginsNone')
            }}
          </p>
          <UiAlert v-if="lacksLogin" role="note" data-testid="setup-login-missing">
            <UiAlertTitle>{{ t('host.setup.missingTitle') }}</UiAlertTitle>
            <UiAlertDescription>
              <p>{{ t('host.setup.missingText') }}</p>
              <NuxtLink class="underline" :to="settingsLink('runner-login')">{{
                t('host.setup.settingsLink')
              }}</NuxtLink>
            </UiAlertDescription>
          </UiAlert>
        </ViewState>
      </UiFieldGroup>
    </ViewState>
  </FormDialog>
</template>
