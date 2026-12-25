<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// The project whose decision records bind every project.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const projects = useProjectListQuery(false)
const archived = useProjectListQuery(true)

const choice = ref('')
const error = ref<string | undefined>()
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    choice.value = value.decisions_project ?? ''
  },
  { immediate: true },
)

/** A project that is chosen and archived stays in the list, marked as archived. */
const options = computed(() => {
  const list = [
    { value: '', label: t('settings.decisions.none') },
    ...projects.items.value.map((project) => ({ value: project.id, label: project.name })),
  ]
  const current = choice.value
  if (!current || list.some((option) => option.value === current)) return list
  const gone = archived.items.value.find((project) => project.id === current)
  return [
    ...list,
    {
      value: current,
      label: gone ? t('settings.decisions.archived', { name: gone.name }) : t('settings.decisions.unknown'),
    },
  ]
})

async function save() {
  failure.value = null
  error.value = undefined
  busy.value = true
  try {
    // Only this field: the server keeps the others. `null` clears it.
    await mutations.replaceSettings.mutateAsync({ decisions_project: choice.value || null })
    touched.value = false
    notify.success(t('settings.decisions.done'))
  } catch (cause) {
    const result = describeFailure(cause)
    failure.value = t(result.messageKey)
    error.value = result.fields.decisions_project
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.decisions.title') }}</h2>
      <UiCardDescription>{{ t('settings.decisions.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <div v-if="settings.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-10" />
        <UiSkeleton class="h-10" />
      </div>
      <UiAlert
        v-else-if="settings.status.value === 'error' && !settings.data.value"
        variant="destructive"
        role="alert"
      >
        <CircleAlert />
        <UiAlertDescription>
          <p>{{ t(describeFailure(settings.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="settings.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <form v-else novalidate class="flex flex-col gap-4" @submit.prevent="save">
        <UiAlert v-if="settings.status.value === 'error'" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription>
            <p>{{ t(describeFailure(settings.error.value).messageKey) }}</p>
            <UiButton type="button" variant="outline" size="sm" class="mt-3" @click="settings.refetch()">
              {{ t('states.error.retry') }}
            </UiButton>
          </UiAlertDescription>
        </UiAlert>
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <SelectField
          v-model="choice"
          :label="t('settings.decisions.label')"
          :options="options"
          :error="error"
          @update:model-value="touched = true"
        />
        <div>
          <UiButton type="submit" :disabled="busy">{{ t('settings.decisions.save') }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
