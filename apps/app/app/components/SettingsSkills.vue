<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The skills repository that holds the rules of the agent steps, and the pin: a commit or a tag.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()

const values = ref<SkillsValues>({ repository_url: '', ref: '' })
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    values.value = { ...value.skills }
  },
  { immediate: true },
)

async function save() {
  const current = settings.data.value
  if (!current) return
  failure.value = null
  errors.value = {}
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync(skillsBody(values.value, current))
    touched.value = false
    notify.success(t('settings.skills.done'))
  } catch (error) {
    const result = describeFailure(error)
    failure.value = t(result.messageKey)
    errors.value = result.fields
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.skills.title') }}</h2>
      <UiCardDescription>{{ t('settings.skills.text') }}</UiCardDescription>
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
        <UiAlertDescription>
          <p>{{ t(describeFailure(settings.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="settings.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <form v-else novalidate class="flex flex-col gap-4" @submit.prevent="save">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <TextField
          v-model="values.repository_url"
          :label="t('settings.skills.repository.label')"
          :hint="t('settings.skills.repository.hint')"
          :error="errors['skills.repository_url']"
          :maxlength="500"
          mono
          @update:model-value="touched = true"
        />
        <TextField
          v-model="values.ref"
          :label="t('settings.skills.ref.label')"
          :hint="t('settings.skills.ref.hint')"
          :error="errors['skills.ref']"
          :maxlength="200"
          mono
          @update:model-value="touched = true"
        />
        <div>
          <UiButton type="submit" :disabled="busy">{{ t('settings.skills.save') }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
