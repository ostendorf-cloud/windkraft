<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Create an API token. The new token goes to the parent, which shows
// it once.
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ created: [token: string] }>()

const { t } = useI18n()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const access = ref<Schemas['ApiTokenAccess']>('full')
const accessOptions = computed(() =>
  ['full', 'read', 'create_tasks'].map((value) => ({ value, label: t(`settings.tokens.kinds.${value}`) })),
)
const expiryChoices = ['unlimited', '30', '90', '365'] as const
const options = computed(() =>
  expiryChoices.map((value) => ({ value, label: t(`settings.tokens.expiry.${value}`) })),
)

const name = ref('')
const expiry = ref<string>('90')
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  name.value = ''
  access.value = 'full'
  expiry.value = '90'
  errors.value = {}
  failure.value = null
})

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = {}
  if (name.value.trim() === '') {
    errors.value = { name: 'errors.field.required' }
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    // The token goes to the dialog that shows it and to nothing else.
    const result = await mutations.createApiToken({
      name: name.value.trim(),
      access: access.value,
      expires_in_days: expiry.value === 'unlimited' ? null : (Number(expiry.value) as 30 | 90 | 365),
    })
    emit('created', result.token)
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
    :title="t('settings.tokens.create.title')"
    :description="t('settings.tokens.create.description')"
    :submit-label="t('settings.tokens.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="name"
        :label="t('settings.tokens.name')"
        :hint="t('settings.tokens.create.nameHint')"
        :error="errors.name"
        :maxlength="100"
        required
      />
      <SelectField
        v-model="access"
        :label="t('settings.tokens.access')"
        :hint="t(`settings.tokens.hints.${access}`)"
        :options="accessOptions"
        :error="errors.access"
        required
      />
      <SelectField
        v-model="expiry"
        :label="t('settings.tokens.create.expires')"
        :hint="t('settings.tokens.create.expiresHint')"
        :options="options"
        :error="errors.expires_in_days"
        required
      />
    </UiFieldGroup>
  </FormDialog>
</template>
