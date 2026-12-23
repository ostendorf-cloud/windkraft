<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Add or change a host. A host is added with a command that the person runs on the machine, or over
// SSH: then the dialog shows its public key and the line for `authorized_keys`, which the person puts on
// the host before the first check. A host that was added with its command has only a name to change.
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
// The host that was just added: the dialog then shows its key.
const added = ref<Schemas['Host'] | null>(null)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = hostValues(props.host)
  errors.value = {}
  failure.value = null
  added.value = null
})

const shown = computed(() => added.value ?? props.host ?? null)
const keyOptions = computed(() => [
  ...(props.host ? [{ value: 'keep', label: t('host.field.keyKeep') }] : []),
  { value: 'generate', label: t('host.field.keyGenerate') },
  { value: 'paste', label: t('host.field.keyPaste') },
])
const connectionOptions = computed(() => [
  { value: 'command', label: t('host.field.connectionCommand') },
  { value: 'ssh', label: t('host.field.connectionSsh') },
])
const byCommand = computed(() => values.value.connection === 'command')
const description = computed(() => {
  if (props.host) return byCommand.value ? t('host.edit.commandDescription') : t('host.edit.description')
  return byCommand.value ? t('host.create.commandDescription') : t('host.create.description')
})

async function submit() {
  failure.value = null
  errors.value = validateHost(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    if (props.host) {
      const saved = await mutations.replaceHost.mutateAsync({
        id: props.host.id,
        host: hostUpdateBody(values.value),
      })
      notify.success(t('host.edit.done'))
      // A new key has to be put on the host: show it, like after adding a host.
      if (byCommand.value || values.value.key_source === 'keep') open.value = false
      else added.value = saved
    } else {
      added.value = await mutations.createHost.mutateAsync(hostCreateBody(values.value))
    }
    // The pasted key does not stay in the form.
    values.value.private_key = ''
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    failure.value = t(result.messageKey)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    notify.success(t('host.key.copied'))
  } catch {
    notify.error(t('host.key.copyFailed'))
  }
}
</script>

<template>
  <HostCommandDialog v-if="added && added.connection === 'command'" v-model:open="open" :host="added" />
  <UiDialog v-else-if="added" v-model:open="open">
    <UiDialogContent class="max-h-dvh overflow-y-auto sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ t('host.key.title', { name: added.name }) }}</UiDialogTitle>
        <UiDialogDescription>{{ t('host.key.description', { user: added.login_user }) }}</UiDialogDescription>
      </UiDialogHeader>
      <HostKeyView :host="added" @copy="copy" />
      <UiDialogFooter>
        <UiButton type="button" @click="open = false">{{ t('host.key.done') }}</UiButton>
      </UiDialogFooter>
    </UiDialogContent>
  </UiDialog>
  <FormDialog
    v-else
    ref="dialog"
    v-model:open="open"
    :title="host ? t('host.edit.title') : t('host.create.title')"
    :description="description"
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
      <SelectField
        v-if="!host"
        v-model="values.connection"
        :label="t('host.field.connection')"
        :options="connectionOptions"
      />
      <template v-if="!byCommand">
        <TextField
          v-model="values.address"
          :label="t('host.field.address')"
          :hint="t('host.field.addressHint')"
          :error="errors.address"
          :maxlength="253"
          mono
          required
        />
        <TextField
          v-model="values.port"
          type="number"
          :label="t('host.field.port')"
          :error="errors.port"
          :min="1"
          :max="65535"
          required
        />
        <TextField
          v-model="values.login_user"
          :label="t('host.field.user')"
          :hint="t('host.field.userHint')"
          :error="errors.login_user"
          :maxlength="32"
          mono
          required
        />
        <SelectField v-model="values.key_source" :label="t('host.field.key')" :options="keyOptions" />
        <TextAreaField
          v-if="values.key_source === 'paste'"
          v-model="values.private_key"
          :label="t('host.field.privateKey')"
          :hint="t('host.field.privateKeyHint')"
          :error="errors.private_key"
          :rows="6"
          mono
          required
        />
        <HostKeyView v-if="shown && values.key_source === 'keep'" :host="shown" @copy="copy" />
      </template>
    </UiFieldGroup>
  </FormDialog>
</template>
