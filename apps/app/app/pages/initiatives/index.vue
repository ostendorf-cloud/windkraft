<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import { initiativeStates } from '@windkraft/api-client'
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const notify = useNotify()
const mutations = useInitiativeMutations()
useHead({ title: () => t('initiatives.title') })

// The state filter lives in the URL. An empty value means no filter.
const stateParam = useQueryParam('state')
const stateModel = computed({
  get: () => stateParam.value ?? '',
  set: (value: string) => {
    stateParam.value = value || null
  },
})
const filters = computed(() => ({
  states: initiativeStates.filter((s) => s === stateParam.value) as Schemas['InitiativeState'][],
}))
const stateOptions = computed(() => [
  { value: '', label: t('filters.all') },
  ...initiativeStates.map((s) => ({ value: s, label: t(`initiatives.state.${s}`) })),
])

const { query, items } = useInitiativesQuery(filters)
const status = useViewState(query, () => items.value.length)

const creating = ref(false)
const values = ref<InitiativeFormValues>({ title: '', idea: '' })
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const dialog = ref<{ focusInvalid: () => void } | null>(null)

watch(creating, (open) => {
  if (open) return
  errors.value = {}
  failure.value = null
})

async function submit() {
  failure.value = null
  errors.value = validateInitiativeForm(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const created = await mutations.create.mutateAsync(buildInitiativeCreate(values.value))
    creating.value = false
    values.value = { title: '', idea: '' }
    notify.success(t('initiatives.create.done'))
    await navigateTo(localePath(`/initiatives/${created.id}`))
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    failure.value = t(result.messageKey)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ViewFrame
    :title="t('initiatives.title')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('initiatives.empty.title')"
    :empty-text="t('initiatives.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="stateModel" :label="t('initiatives.filter')" :options="stateOptions" />
      <UiButton @click="creating = true">
        <Plus />
        {{ t('initiatives.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('initiatives.create.button') }}
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="initiative in items" :key="initiative.id">
        <UiItem as-child variant="outline" size="sm">
          <NuxtLink :to="localePath(`/initiatives/${initiative.id}`)">
            <UiItemContent class="min-w-0">
              <UiItemTitle class="w-full min-w-0 items-start">
                <span class="shrink-0 tabular-nums text-muted-foreground">#{{ initiative.number }}</span>
                <span class="min-w-0 wrap-anywhere">{{ initiative.title }}</span>
              </UiItemTitle>
              <UiItemDescription>
                {{ t('initiatives.updated', { time: format.relative(initiative.updated_at) }) }}
              </UiItemDescription>
            </UiItemContent>
            <UiItemActions class="shrink-0">
              <InitiativeStateBadge :state="initiative.state" />
            </UiItemActions>
          </NuxtLink>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
    <template #dialogs>
      <FormDialog
        ref="dialog"
        v-model:open="creating"
        :title="t('initiatives.create.title')"
        :description="t('initiatives.create.description')"
        :submit-label="t('initiatives.create.submit')"
        :busy="busy"
        :failure="failure"
        @submit="submit"
      >
        <TextField
          v-model="values.title"
          :label="t('initiatives.field.title')"
          :maxlength="initiativeTitleMaxLength"
          :error="errors.title"
          required
        />
        <TextAreaField
          v-model="values.idea"
          :label="t('initiatives.field.idea')"
          :maxlength="ideaMaxLength"
          :rows="6"
          :error="errors.idea"
          required
        />
      </FormDialog>
    </template>
  </ViewFrame>
</template>
