<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Add or rename a host. After a host is added, the dialog shows the command that the person runs on the
// machine.
const props = defineProps<{ host?: Schemas['Host'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const values = ref<HostValues>(hostValues(props.host))
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
// The host that was just added: the dialog then shows its command.
const added = ref<Schemas['Host'] | null>(null)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = hostValues(props.host)
  errors.value = {}
  failure.value = null
  added.value = null
})

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = validateHost(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    if (props.host) {
      await mutations.replaceHost.mutateAsync({ id: props.host.id, host: hostBody(values.value) })
      notify.success(t('host.edit.done'))
      open.value = false
    } else {
      added.value = await mutations.createHost.mutateAsync(hostBody(values.value))
    }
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
  <HostCommandDialog v-if="added" v-model:open="open" :host="added" />
  <FormDialog
    v-else
    ref="dialog"
    v-model:open="open"
    :title="host ? t('host.edit.title') : t('host.create.title')"
    :description="host ? t('host.edit.description') : t('host.create.description')"
    :submit-label="host ? t('host.edit.submit') : t('host.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="values.name"
        :label="t('host.field.name')"
        :error="errors.name"
        :maxlength="60"
        required
      />
    </UiFieldGroup>
  </FormDialog>
</template>
