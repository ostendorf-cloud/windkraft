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

async function submit() {
  failure.value = null
  errors.value = validateProvider(values.value, props.account ? [] : props.names)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const name = props.account?.name ?? values.value.name.trim()
    if (props.account) {
      await mutations.updateProviderAccount.mutateAsync({ name, changes: providerPatchBody(values.value) })
    } else {
      await mutations.createProviderAccount.mutateAsync(providerCreateBody(props.provider, values.value))
    }
    const change = runnerChanges(
      props.account?.runners.map((runner) => runner.runner_id) ?? [],
      values.value.runnerIds,
    )
    for (const runnerId of change.attach) {
      await mutations.attachProviderAccount.mutateAsync({ name, runnerId })
    }
    for (const runnerId of change.detach) {
      await mutations.detachProviderAccount.mutateAsync({ name, runnerId })
    }
    notify.success(props.account ? t('providers.dialog.edited') : t('providers.dialog.created'))
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = Object.fromEntries(Object.entries(result.fields).map(([field, key]) => [field, key]))
    failure.value = failureText(error, t)
    if (error instanceof ApiError) dialog.value?.focusInvalid()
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
</template>
