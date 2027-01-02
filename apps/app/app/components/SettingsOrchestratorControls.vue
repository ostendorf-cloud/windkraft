<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The token shows once and is gone when its dialog closes.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const localePath = useLocalePath()
const mutations = useOrchestratorMutations()
const orchestrator = useOrchestratorQuery()
const status = useViewState(orchestrator, () => (orchestrator.data.value ? 1 : 0))
const busy = defineModel<boolean>('busy', { required: true })
const replacing = ref(false)
const revoking = ref(false)
const token = ref('')
const tokenOpen = computed({
  get: () => token.value !== '',
  set: (value: boolean) => {
    if (!value) token.value = ''
  },
})

// The parent holds `busy`, so it changes only with the next render.
let sending = false
async function run(action: () => Promise<unknown>, done: string) {
  if (sending || busy.value) return
  sending = true
  busy.value = true
  try {
    await action()
    notify.success(done)
  } catch (error) {
    notify.failure(error)
  } finally {
    sending = false
    busy.value = false
  }
}

// Commit each field independently so a rejected edit cannot hold up the other limit.
function useLimit(key: 'daily_limit_usd' | 'no_reaction_minutes') {
  const draft = ref('')
  const badInput = ref(false)
  const fieldError = ref<string>()
  const failure = ref<string>()
  const touched = ref(false)
  watch(
    () => orchestrator.data.value?.[key],
    (value) => {
      if (!touched.value) draft.value = value?.toString() ?? ''
    },
    { immediate: true },
  )
  const write = useSettingWrite(touched, failure, () => {
    if (!touched.value || badInput.value) return
    fieldError.value = undefined
    const amount = Number(draft.value)
    const blank = draft.value.trim() === ''
    const valid =
      key === 'daily_limit_usd'
        ? blank || (amount > 0 && amount <= 1_000_000)
        : Number.isInteger(amount) && amount >= 5 && amount <= 10080
    if (!valid) {
      fieldError.value = 'errors.field.out_of_range'
      return
    }
    return async (current, latest) => {
      failure.value = undefined
      busy.value = true
      try {
        await mutations.update.mutateAsync(
          key === 'daily_limit_usd'
            ? { daily_limit_usd: blank ? null : amount }
            : { no_reaction_minutes: amount },
        )
        if (!current()) return
        touched.value = false
        notify.success(t('orchestrator.settings.saved'))
      } catch (error) {
        if (!latest()) return
        if (current()) fieldError.value = describeFailure(error).fields[key]
        failure.value = failureText(error, t)
      } finally {
        busy.value = false
      }
    }
  })
  function input(input: HTMLInputElement) {
    write.edit()
    draft.value = input.value
    if (key !== 'daily_limit_usd') return
    badInput.value = input.validity.badInput
    if (badInput.value) fieldError.value = 'errors.field.invalid_format'
    else if (fieldError.value === 'errors.field.invalid_format') fieldError.value = undefined
  }
  return reactive({ draft, fieldError, failure, ...write, input, badInput })
}
const limits = [
  { key: 'limit', min: 0, max: 1000000, field: useLimit('daily_limit_usd') },
  { key: 'noReaction', min: 5, max: 10080, field: useLimit('no_reaction_minutes') },
]

const createToken = () =>
  run(async () => {
    token.value = await mutations.createToken()
  }, t('orchestrator.settings.token.created'))

const revoke = () => run(() => mutations.revokeToken.mutateAsync(), t('orchestrator.settings.token.revoked'))
</script>

<template>
  <CustomSettingsCard :title="t('orchestrator.settings.controls')">
    <ViewState
      :status="status"
      :error="orchestrator.error.value"
      shape="form"
      @retry="orchestrator.refetch()"
    >
      <div v-if="orchestrator.data.value" class="flex flex-col gap-6">
        <form
          v-for="{ key, min, max, field } in limits"
          :key="key"
          novalidate
          class="flex flex-col items-start gap-3"
          @submit.prevent="field.commit()"
          @change="field.commitField"
          @focusout="key === 'limit' && field.leave()"
          @keydown.enter="field.commitField"
        >
          <TextField
            :model-value="field.draft"
            setting
            type="number"
            :min="min"
            :max="max"
            :label="
              key === 'limit' ? t('orchestrator.settings.limit') : t('orchestrator.settings.noReaction')
            "
            :hint="
              key === 'limit'
                ? t('orchestrator.settings.limitHint')
                : t('orchestrator.settings.noReactionHint')
            "
            :error="field.fieldError"
            @number-input="field.input"
          />
          <p v-if="field.failure" role="alert" class="text-sm text-destructive">{{ field.failure }}</p>
          <PendingButton
            v-if="field.retryable"
            type="button"
            :pending="busy"
            :disabled="field.badInput"
            @mousedown.prevent
            @click="field.retry()"
            >{{ t('states.error.retry') }}</PendingButton
          >
        </form>

        <SettingsOrchestratorRules />
        <section class="flex flex-col gap-3" :aria-label="t('orchestrator.settings.token.title')">
          <h3 class="text-sm font-semibold">{{ t('orchestrator.settings.token.title') }}</h3>
          <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.token.text') }}</p>
          <dl
            v-if="orchestrator.data.value.token"
            class="grid grid-cols-[auto_1fr] gap-x-3 text-sm text-muted-foreground"
          >
            <dt>{{ t('settings.tokens.created') }}</dt>
            <dd class="min-w-0 wrap-anywhere">
              {{ format.dateTime(orchestrator.data.value.token.created_at) }} ·
              {{ orchestrator.data.value.token.created_by }}
            </dd>
            <dt>{{ t('settings.tokens.lastUsed') }}</dt>
            <dd>
              {{
                orchestrator.data.value.token.last_used_at
                  ? format.dateTime(orchestrator.data.value.token.last_used_at)
                  : t('settings.tokens.neverUsed')
              }}
            </dd>
          </dl>
          <p v-else class="text-sm">{{ t('orchestrator.settings.token.none') }}</p>
          <div class="flex flex-wrap gap-2">
            <template v-if="orchestrator.data.value.token">
              <PendingButton variant="outline" :pending="busy" @click="replacing = true">
                {{ t('orchestrator.settings.token.replace') }}
              </PendingButton>
              <PendingButton variant="outline" :pending="busy" @click="revoking = true">
                {{ t('orchestrator.settings.token.revoke') }}
              </PendingButton>
            </template>
            <PendingButton v-else :pending="busy" @click="createToken">
              {{ t('orchestrator.settings.token.create') }}
            </PendingButton>
          </div>
        </section>
        <NuxtLink
          :to="localePath('/orchestrator')"
          class="text-sm text-primary underline underline-offset-4"
          >{{ t('orchestrator.settings.log') }}</NuxtLink
        >
      </div>
    </ViewState>
    <TokenDialog
      v-model:open="tokenOpen"
      :token="token"
      :title="t('orchestrator.settings.token.dialogTitle')"
      :hint="t('orchestrator.settings.token.dialogHint')"
    />
    <ConfirmDialog
      v-model:open="replacing"
      :title="t('orchestrator.settings.token.replaceTitle')"
      :description="t('orchestrator.settings.token.lost')"
      :confirm-label="t('orchestrator.settings.token.replace')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="createToken"
    />
    <ConfirmDialog
      v-model:open="revoking"
      :title="t('orchestrator.settings.token.revokeTitle')"
      :description="t('orchestrator.settings.token.lost')"
      :confirm-label="t('orchestrator.settings.token.revoke')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="revoke"
    />
  </CustomSettingsCard>
</template>
