<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'

// "Mark as published": the version and the time. The dialog names what happens to `next` and that
// it cannot be undone. The input stays when the request fails.
const props = defineProps<{ projectId: string; suggested: string }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ published: [version: string] }>()
const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const version = ref('')
const time = ref('')
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const id = useId()

watch(open, (isOpen) => {
  if (!isOpen) return
  version.value = props.suggested
  time.value = ''
  errors.value = {}
  failure.value = null
})

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = {}
  const parsed = parseVersion(version.value)
  if (!parsed) {
    errors.value = { release: 'releases.field.invalid' }
    return
  }
  busy.value = true
  try {
    await mutations.publishRelease.mutateAsync({
      projectId: props.projectId,
      version: parsed,
      // The field holds the local time of the person.
      ...(time.value ? { publishedAt: new Date(time.value).toISOString() } : {}),
    })
    open.value = false
    notify.success(t('releases.publish.done', { version: parsed }))
    emit('published', parsed)
  } catch (error) {
    if (error instanceof ApiError && error.code === 'invalid_state') {
      failure.value = t('releases.publish.otherTime')
    } else {
      const result = describeFailure(error)
      errors.value = result.fields
      failure.value = failureText(error, t)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="t('releases.publish.title')"
    :description="t('releases.publish.description')"
    :submit-label="t('releases.publish.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <UiField :data-invalid="!!errors.release">
        <UiFieldLabel :for="`${id}-version`">{{ t('releases.field.version') }}</UiFieldLabel>
        <UiInput
          :id="`${id}-version`"
          v-model="version"
          :placeholder="t('releases.field.placeholder')"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          aria-required="true"
          :aria-invalid="!!errors.release"
        />
        <UiFieldError :errors="[errors.release ? t(errors.release) : undefined]" />
      </UiField>
      <UiField :data-invalid="!!errors.published_at">
        <UiFieldLabel :for="`${id}-time`">{{ t('releases.publish.time') }}</UiFieldLabel>
        <UiInput
          :id="`${id}-time`"
          v-model="time"
          type="datetime-local"
          :aria-invalid="!!errors.published_at"
          :aria-describedby="`${id}-time-hint`"
        />
        <UiFieldDescription :id="`${id}-time-hint`">{{ t('releases.publish.timeHint') }}</UiFieldDescription>
        <UiFieldError :errors="[errors.published_at ? t('releases.publish.future') : undefined]" />
      </UiField>
    </UiFieldGroup>
    <ul class="flex list-disc flex-col gap-1 pl-5 text-sm">
      <li>{{ t('releases.publish.next') }}</li>
      <li>{{ t('releases.publish.finished') }}</li>
      <li>{{ t('releases.note') }}</li>
      <li class="font-medium">{{ t('releases.publish.undo') }}</li>
    </ul>
  </FormDialog>
</template>
