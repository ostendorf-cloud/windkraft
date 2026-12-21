<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, type Schemas } from '@windkraft/api-client'

// Add an account of one provider or change one. The runners are a multi-select: saving puts the account on the
// chosen runners and takes it off the ones that are not chosen.
const props = defineProps<{
  provider: Schemas['AgentType']
  account?: Schemas['ProviderAccount']
  runners: Schemas['Runner'][]
  names: string[]
}>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const values = ref<ProviderValues>(providerValues(props.account))
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = providerValues(props.account)
  errors.value = {}
  failure.value = null
})

const billingOptions = computed(() =>
  (['subscription', 'api'] as const).map((billing) => ({
    value: billing,
    label: label('provider.billing', billing),
  })),
)
// An account made by a runner has unknown billing: it stays a choice until the person sets it.
const billings = computed(() =>
  values.value.billing === 'unknown'
    ? [...billingOptions.value, { value: 'unknown', label: label('provider.billing', 'unknown') }]
    : billingOptions.value,
)
const warns = computed(() => storedSignInWarning(props.provider, values.value.billing))

function toggle(id: string, on: boolean) {
  values.value.runnerIds = on
    ? [...values.value.runnerIds, id]
    : values.value.runnerIds.filter((item) => item !== id)
}

// The account exists once it was created, also when a runner could not take it: saving again changes it.
const createdName = ref<string | null>(null)
// The runners that hold another account of this program. They are replaced only after a confirm.
const conflicts = ref<string[]>([])
const replaceOpen = computed({
  get: () => conflicts.value.length > 0,
  set: (value: boolean) => {
    if (!value) conflicts.value = []
  },
})
const runnerNames = (ids: readonly string[]) =>
  ids.map((id) => props.runners.find((runner) => runner.id === id)?.name ?? id).join(', ')

watch(open, (isOpen) => {
  if (isOpen) createdName.value = null
})

async function attachAll(name: string, ids: readonly string[], replace: boolean): Promise<string[]> {
  const asked: string[] = []
  const failed: { id: string; error: unknown }[] = []
  for (const runnerId of ids) {
    try {
      await mutations.attachProviderAccount.mutateAsync({ name, runnerId, replace })
    } catch (error) {
      if (!replace && isReplaceConflict(error)) asked.push(runnerId)
      else failed.push({ id: runnerId, error })
    }
  }
  if (failed.length > 0) {
    failure.value = t('providers.dialog.attachFailed', {
      runners: runnerNames(failed.map((item) => item.id)),
      reason: failureText(failed[0]?.error, t),
    })
  }
  conflicts.value = asked
  return failed.map((item) => item.id)
}

function finish() {
  notify.success(props.account ? t('providers.dialog.edited') : t('providers.dialog.created'))
  open.value = false
  createdName.value = null
}

async function submit() {
  failure.value = null
  const existing = props.account?.name ?? createdName.value
  errors.value = validateProvider(values.value, existing ? [] : props.names)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const name = existing ?? values.value.name.trim()
    if (existing) {
      await mutations.updateProviderAccount.mutateAsync({ name, changes: providerPatchBody(values.value) })
    } else {
      await mutations.createProviderAccount.mutateAsync(providerCreateBody(props.provider, values.value))
      createdName.value = name
    }
    const change = runnerChanges(
      props.account?.runners.map((runner) => runner.runner_id) ?? [],
      values.value.runnerIds,
    )
    const failed = await attachAll(name, change.attach, false)
    for (const runnerId of change.detach) {
      await mutations.detachProviderAccount.mutateAsync({ name, runnerId })
    }
    // A runner that failed or waits for a confirm keeps the dialog open: the account is saved already.
    if (failed.length === 0 && conflicts.value.length === 0) finish()
  } catch (error) {
    const result = describeFailure(error)
    errors.value = Object.fromEntries(Object.entries(result.fields).map(([field, key]) => [field, key]))
    failure.value = failureText(error, t)
    if (error instanceof ApiError) dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}

async function replaceConfirmed() {
  const name = props.account?.name ?? createdName.value
  if (!name) return
  const ids = [...conflicts.value]
  busy.value = true
  try {
    const failed = await attachAll(name, ids, true)
    if (failed.length === 0) finish()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="dialog"
    v-model:open="open"
    :title="
      account
        ? t('providers.dialog.editTitle', { name: account.name })
        : t('providers.dialog.addTitle', { program: t(`signIn.agent.${provider}`) })
    "
    :description="t('providers.dialog.description', { program: t(`signIn.agent.${provider}`) })"
    :submit-label="account ? t('providers.dialog.save') : t('providers.dialog.create')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-if="!account"
        v-model="values.name"
        :label="t('providers.dialog.name')"
        :hint="t('providers.dialog.nameHint')"
        :error="errors.name"
        :maxlength="60"
        mono
        required
      />
      <SelectField
        v-model="values.billing"
        :label="t('providers.dialog.kind')"
        :hint="t('providers.dialog.kindHint')"
        :options="billings"
      />
      <TextField
        v-model="values.reserve"
        :label="t('providers.dialog.reserve')"
        :hint="t('providers.dialog.reserveHint')"
        :error="errors.reserve"
        type="number"
        :min="0"
        :max="90"
      />
      <UiField orientation="horizontal">
        <UiCheckbox id="provider-public" v-model="values.publicProjects" />
        <UiFieldContent>
          <UiFieldLabel for="provider-public">{{ t('providers.dialog.publicProjects') }}</UiFieldLabel>
          <UiFieldDescription>{{ t('providers.dialog.publicProjectsHint') }}</UiFieldDescription>
          <p v-if="warns" class="text-sm text-muted-foreground" data-testid="provider-public-warning">
            {{ t('providers.dialog.publicProjectsWarning') }}
            <a
              :href="codexPublicRepoWarningUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="text-primary underline underline-offset-4"
              >{{ t('providers.dialog.publicProjectsWarningSource') }}</a
            >
          </p>
        </UiFieldContent>
      </UiField>
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('providers.dialog.runners') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('providers.dialog.runnersHint') }}</UiFieldDescription>
        <p v-if="runners.length === 0" class="text-sm text-muted-foreground">
          {{ t('providers.dialog.noRunners') }}
        </p>
        <UiField v-for="runner in runners" :key="runner.id" orientation="horizontal">
          <UiCheckbox
            :id="`provider-runner-${runner.id}`"
            :model-value="values.runnerIds.includes(runner.id)"
            @update:model-value="toggle(runner.id, $event === true)"
          />
          <UiFieldLabel :for="`provider-runner-${runner.id}`">{{ runner.name }}</UiFieldLabel>
        </UiField>
      </UiFieldSet>
    </UiFieldGroup>
  </FormDialog>
  <ConfirmDialog
    v-model:open="replaceOpen"
    :title="t('providers.dialog.replaceTitle', { runners: runnerNames(conflicts) })"
    :description="
      t('providers.dialog.replaceText', {
        runners: runnerNames(conflicts),
        account: account?.name ?? createdName ?? values.name.trim(),
      })
    "
    :confirm-label="t('providers.account.replace')"
    :cancel-label="t('dialog.cancel')"
    @confirm="replaceConfirmed"
  />
</template>
