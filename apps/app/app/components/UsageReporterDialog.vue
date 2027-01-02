<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Add a computer that reports usage: its name and the provider account its sessions count on. The new
// token goes to the parent, which shows it once.
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ created: [token: string] }>()

const { t } = useI18n()
const mutations = useAdminMutations()
const accounts = useProviderAccountsQuery()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const options = computed(() =>
  (accounts.data.value?.items ?? []).map((a) => ({ value: a.name, label: a.name })),
)

const name = ref('')
const account = ref('')
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  name.value = ''
  account.value = ''
  errors.value = {}
  failure.value = null
})
// The first account is chosen, also when the list arrives after the dialog opened.
watchEffect(() => {
  if (open.value && account.value === '') account.value = options.value[0]?.value ?? ''
})

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = {}
  if (name.value.trim() === '') errors.value.name = 'errors.field.required'
  if (account.value === '') errors.value.account = 'errors.field.required'
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    // The token goes to the dialog that shows it and to nothing else.
    const result = await mutations.createUsageReporter({ name: name.value.trim(), account: account.value })
    emit('created', result.token)
    open.value = false
  } catch (error) {
    errors.value = describeFailure(error).fields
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
    :title="t('settings.reporters.create.title')"
    :description="t('settings.reporters.create.description')"
    :submit-label="t('settings.reporters.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="name"
        :label="t('settings.reporters.name')"
        :hint="t('settings.reporters.create.nameHint')"
        :error="errors.name"
        :maxlength="100"
        required
      />
      <SelectField
        v-model="account"
        :label="t('settings.reporters.create.account')"
        :hint="t('settings.reporters.create.accountHint')"
        :options="options"
        :error="errors.account"
        required
      />
    </UiFieldGroup>
  </FormDialog>
</template>
