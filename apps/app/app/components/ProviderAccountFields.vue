<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The fields of an account, for the dialog of the Providers page and for the host of a runner: its name, its
// kind, the reserve and whether it serves public projects. `renames` says that the account exists already.
const props = defineProps<{
  provider: Schemas['AgentType']
  withName: boolean
  renames?: boolean
  errors: FormErrors
}>()
const values = defineModel<ProviderValues>('values', { required: true })

const { t } = useI18n()
const label = useEnumLabel()
const id = useId()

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
</script>

<template>
  <TextField
    v-if="withName"
    v-model="values.name"
    :label="t('providers.dialog.name')"
    :hint="t(renames ? 'providers.dialog.renameHint' : 'providers.dialog.nameHint')"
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
    <UiCheckbox :id="id" v-model="values.publicProjects" />
    <UiFieldContent>
      <UiFieldLabel :for="id">{{ t('providers.dialog.publicProjects') }}</UiFieldLabel>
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
</template>
