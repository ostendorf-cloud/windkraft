<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The conversation about an initiative: an agent of the installation answers each message, or the client of
// an agent does it. The turns run on their own choice, or on the default of the installation without one.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const settings = useSettingsQuery()
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})

const turns = ref(false)
const choice = ref<ChoiceValues | null>(null)
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

const touched = ref(false)
watch(
  () => settings.data.value,
  (value) => {
    if (!value || touched.value) return
    turns.value = value.initiative_turns ?? false
    choice.value = value.initiative_run ? choiceValues(value.initiative_run) : null
  },
  { immediate: true },
)

const ownChoice = computed({
  get: () => choice.value !== null,
  set: (value: boolean) => {
    touched.value = true
    choice.value = value ? { provider: 'claude', account: '', model: '', thinking: '' } : null
  },
})

async function save() {
  const current = settings.data.value
  if (!current) return
  failure.value = null
  errors.value = choice.value ? validateChoice('initiative_run', choice.value, accounts.value) : {}
  if (Object.keys(errors.value).length > 0) return
  busy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({
      ...current,
      ...keepRuns(current),
      initiative_turns: turns.value,
      initiative_run: choice.value ? choiceBody(choice.value) : null,
    })
    touched.value = false
    notify.success(t('settings.conversation.done'))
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
      <h2 class="leading-none font-semibold">{{ t('settings.conversation.title') }}</h2>
      <UiCardDescription>{{ t('settings.conversation.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <form class="flex flex-col gap-4" novalidate @submit.prevent="save">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <UiField orientation="horizontal">
          <UiSwitch
            id="conversation-turns"
            v-model="turns"
            :disabled="!settings.data.value"
            @update:model-value="touched = true"
          />
          <UiFieldContent>
            <UiFieldLabel for="conversation-turns">{{ t('settings.conversation.turns') }}</UiFieldLabel>
            <UiFieldDescription>{{ t('settings.conversation.turnsHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
        <template v-if="turns">
          <UiField orientation="horizontal">
            <UiSwitch id="conversation-own" v-model="ownChoice" />
            <UiFieldContent>
              <UiFieldLabel for="conversation-own">{{ t('settings.conversation.own') }}</UiFieldLabel>
              <UiFieldDescription>{{ t('settings.conversation.ownHint') }}</UiFieldDescription>
            </UiFieldContent>
          </UiField>
          <RunChoiceFields
            v-if="choice"
            v-model="choice"
            prefix="initiative_run"
            :accounts="accounts"
            :known-models="knownModels"
            :thinking-levels="thinkingLevels"
            :errors="errors"
            @update:model-value="touched = true"
          />
        </template>
        <div>
          <UiButton type="submit" :disabled="busy || !settings.data.value">{{
            t('settings.conversation.save')
          }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
