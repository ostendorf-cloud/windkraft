<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The default limits of every task. A task that reaches one stops before its next run and waits for a
// person. A task can set its own limits. All fields empty means no limit.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()

const drafts = ref<LimitDrafts>(emptyLimitDrafts())
const errors = ref<Partial<Record<LimitField, string>>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    drafts.value = limitDrafts(value.task_limits)
  },
  { immediate: true },
)

async function save() {
  const current = settings.data.value
  if (!current) return
  failure.value = null
  const result = limitsBody(drafts.value)
  errors.value = result.errors
  if (Object.keys(result.errors).length > 0) return
  busy.value = true
  try {
    const saved = await mutations.replaceSettings.mutateAsync({
      suggestion_projects: current.suggestion_projects,
      skills: current.skills,
      independent_family: current.independent_family,
      ...keepRuns(current),
      task_limits: result.body,
    })
    drafts.value = limitDrafts(saved.task_limits)
    touched.value = false
    notify.success(t('settings.limits.done'))
  } catch (error) {
    failure.value = t(describeFailure(error).messageKey)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.limits.title') }}</h2>
      <UiCardDescription>{{ t('settings.limits.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <div v-if="settings.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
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
        <TaskLimitFields v-model="drafts" :errors="errors" @update:model-value="touched = true" />
        <div>
          <UiButton type="submit" :disabled="busy">{{ t('settings.limits.save') }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
