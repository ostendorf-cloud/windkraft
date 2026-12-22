<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { suggestionTargets } from '@windkraft/api-client'

// The project that receives the suggestions of each target. "None" keeps them as comments only.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const projects = useProjectListQuery(false)
const archived = useProjectListQuery(true)

const choice = ref<Record<'tool' | 'prompt' | 'skill', string>>({ tool: '', prompt: '', skill: '' })
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    const projects = value.suggestion_projects
    choice.value = { tool: projects.tool ?? '', prompt: projects.prompt ?? '', skill: projects.skill ?? '' }
  },
  { immediate: true },
)

/** The options of one target. A project that is chosen and archived stays in the list, marked as archived. */
function optionsFor(target: 'tool' | 'prompt' | 'skill') {
  const current = choice.value[target]
  const list = options.value
  if (!current || list.some((option) => option.value === current)) return list
  const gone = archived.items.value.find((project) => project.id === current)
  return [
    ...list,
    {
      value: current,
      label: gone
        ? t('settings.suggestions.archivedProject', { name: gone.name })
        : t('settings.suggestions.unknownProject'),
    },
  ]
}

const options = computed(() => [
  { value: '', label: t('settings.suggestions.none') },
  ...projects.items.value.map((project) => ({ value: project.id, label: project.name })),
])

async function save() {
  failure.value = null
  errors.value = {}
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync(
      settingsBody(choice.value, {
        independent_family: settings.data.value?.independent_family,
        skills: settings.data.value?.skills,
        ...(settings.data.value ? keepRuns(settings.data.value) : {}),
      }),
    )
    touched.value = false
    notify.success(t('settings.suggestions.done'))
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
      <h2 class="leading-none font-semibold">{{ t('settings.suggestions.title') }}</h2>
      <UiCardDescription>{{ t('settings.suggestions.text') }}</UiCardDescription>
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
        <UiAlert v-if="settings.status.value === 'error'" variant="destructive" role="alert">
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
          v-for="target in suggestionTargets"
          :key="target"
          v-model="choice[target]"
          :label="t(`settings.suggestions.target.${target}.label`)"
          :hint="t(`settings.suggestions.target.${target}.hint`)"
          :options="optionsFor(target)"
          :error="errors[`suggestion_projects.${target}`]"
          @update:model-value="touched = true"
        />
        <div>
          <UiButton type="submit" :disabled="busy">{{ t('settings.suggestions.save') }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
