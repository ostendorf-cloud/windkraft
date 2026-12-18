<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Import a workflow from YAML: a file or pasted text. The errors of the server show with their paths.
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()

const text = ref('')
const failure = ref<string | null>(null)
const fieldErrors = ref<[string, string][]>([])
const busy = ref(false)
const fileId = useId()

watch(open, (isOpen) => {
  if (!isOpen) return
  text.value = ''
  failure.value = null
  fieldErrors.value = []
})

// The server takes a body of 1 MiB at most. A larger file is not read at all.
const maxFileBytes = 1024 * 1024

async function onFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  failure.value = null
  if (!file) return
  if (file.size > maxFileBytes) {
    failure.value = t('workflow.import.tooLarge')
    return
  }
  text.value = await file.text()
}

async function submit() {
  failure.value = null
  fieldErrors.value = []
  if (text.value.trim() === '') {
    failure.value = t('errors.field.required')
    return
  }
  busy.value = true
  try {
    const created = await mutations.importWorkflow.mutateAsync(text.value)
    open.value = false
    notify.success(t('workflow.import.done'))
    await navigateTo(localePath(`/workflows/${created.id}`))
  } catch (error) {
    const result = describeFailure(error)
    failure.value = t(result.messageKey)
    fieldErrors.value = Object.entries(result.fields).map(([path, key]) => [path, t(key)])
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    wide
    :title="t('workflow.import.title')"
    :description="t('workflow.import.description')"
    :submit-label="t('workflow.import.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiField>
      <UiFieldLabel :for="fileId">{{ t('workflow.import.file') }}</UiFieldLabel>
      <UiInput :id="fileId" type="file" accept=".yaml,.yml,text/yaml,application/yaml" @change="onFile" />
    </UiField>
    <TextAreaField v-model="text" :label="t('workflow.import.paste')" :rows="12" mono :maxlength="262144" />
    <ul
      v-if="fieldErrors.length"
      class="flex flex-col gap-1 text-sm text-destructive"
      :aria-label="t('workflow.import.errors')"
    >
      <li v-for="[path, message] in fieldErrors" :key="path">
        <span class="font-mono">{{ path }}</span>
        : {{ message }}
      </li>
    </ul>
  </FormDialog>
</template>
