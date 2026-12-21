<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { agentTypes, type Schemas } from '@windkraft/api-client'

// Create or edit a runner: name, account label and the slots per agent type. A created runner
// reports its token to the parent, which shows it once.
const props = defineProps<{ runner?: Schemas['Runner'] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ created: [token: string] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function blank(): RunnerValues {
  return props.runner
    ? runnerValues(props.runner)
    : {
        name: '',
        account: '',
        enabled: true,
        readAccess: true,
        slots: emptySlots(),
        accounts: emptyAccounts(),
      }
}

const values = ref<RunnerValues>(blank())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = blank()
  errors.value = {}
  failure.value = null
})

async function submit() {
  failure.value = null
  errors.value = validateRunner(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const body = runnerBody(values.value)
    if (props.runner) {
      await mutations.replaceRunner.mutateAsync({ id: props.runner.id, runner: body })
      notify.success(t('runner.edit.done'))
    } else {
      // The token goes to the dialog that shows it and to nothing else.
      const result = await mutations.createRunner(body)
      emit('created', result.token)
    }
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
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
    :title="runner ? t('runner.edit.title') : t('runner.create.title')"
    :description="runner ? t('runner.edit.description') : t('runner.create.description')"
    :submit-label="runner ? t('runner.edit.submit') : t('runner.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="values.name"
        :label="t('runner.field.name')"
        :error="errors.name"
        :maxlength="60"
        required
      />
      <TextField
        v-model="values.account"
        :label="t('runner.field.account')"
        :hint="t('runner.field.accountHint')"
        :error="errors.account"
        :maxlength="60"
        mono
        required
      />
      <UiField orientation="horizontal">
        <UiCheckbox id="runner-read-access" v-model="values.readAccess" />
        <UiFieldContent>
          <UiFieldLabel for="runner-read-access">{{ t('runner.field.readAccess') }}</UiFieldLabel>
          <UiFieldDescription>{{ t('runner.field.readAccessHint') }}</UiFieldDescription>
        </UiFieldContent>
      </UiField>
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('runner.field.slots') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('runner.field.slotsHint') }}</UiFieldDescription>
        <TextField
          v-for="(type, index) in agentTypes"
          :key="type"
          :model-value="values.slots[type] ?? ''"
          type="number"
          :label="t('runner.field.slotsFor', { type })"
          :error="errors[`capacity.${type}`] ?? errors[`capacity[${index}].slots`]"
          :min="0"
          :max="50"
          @update:model-value="values.slots[type] = $event"
        />
      </UiFieldSet>
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('runner.field.accounts') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('runner.field.accountsHint') }}</UiFieldDescription>
        <TextField
          v-for="type in agentTypes"
          :key="type"
          :model-value="values.accounts[type] ?? ''"
          :label="t('runner.field.accountFor', { type })"
          :error="errors[`account.${type}`]"
          :maxlength="60"
          mono
          @update:model-value="values.accounts[type] = $event"
        />
      </UiFieldSet>
    </UiFieldGroup>
  </FormDialog>
</template>
