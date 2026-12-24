<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { orchestratorModes, type Schemas } from '@windkraft/api-client'

// The orchestrator: off, built in or an outside session, what it may do alone, its models, limit and
// rules, and its one token. The token shows once and is gone when its dialog closes.
const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const localePath = useLocalePath()
const mutations = useOrchestratorMutations()
const orchestrator = useOrchestratorQuery()
const route = useRoute()

// The section appears after the answer, so a link to it cannot scroll there by itself.
function revealAuthority(element: unknown) {
  if (element instanceof HTMLElement && !revealed && route.hash === '#orchestrator-authority') {
    revealed = true
    void nextTick(() => element.scrollIntoView({ block: 'start' }))
  }
}
let revealed = false

const busy = ref(false)
const replacing = ref(false)
const revoking = ref(false)
const token = ref('')
const tokenOpen = computed({
  get: () => token.value !== '',
  set: (value: boolean) => {
    if (!value) token.value = ''
  },
})

const modeOptions = computed(() =>
  orchestratorModes.map((value) => ({ value, label: label('orchestrator.mode', value) })),
)

async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true
  try {
    await action()
    notify.success(done)
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

const mode = computed({
  get: () => orchestrator.data.value?.mode ?? 'off',
  set: (value: string) =>
    void run(
      () => mutations.update.mutateAsync({ mode: value as Schemas['OrchestratorMode'] }),
      t('orchestrator.settings.saved'),
    ),
})

// The field follows the server until the person types in it.
const minutes = ref('')
const minutesError = ref<string>()
const touched = ref(false)
watch(
  () => orchestrator.data.value?.no_reaction_minutes,
  (value) => {
    if (value !== undefined && !touched.value) minutes.value = String(value)
  },
  { immediate: true },
)
async function saveMinutes() {
  minutesError.value = undefined
  busy.value = true
  try {
    await mutations.update.mutateAsync({ no_reaction_minutes: Number(minutes.value) })
    touched.value = false
    notify.success(t('orchestrator.settings.saved'))
  } catch (error) {
    minutesError.value = describeFailure(error).fields.no_reaction_minutes
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

function setAuthority(key: Schemas['OrchestratorKey'], value: string) {
  void run(
    () =>
      mutations.update.mutateAsync({
        authority: [{ key, mode: value as Schemas['OrchestratorAuthorityMode'] }],
      }),
    t('orchestrator.settings.saved'),
  )
}

const createToken = () =>
  run(async () => {
    token.value = await mutations.createToken()
  }, t('orchestrator.settings.token.created'))

const revoke = () => run(() => mutations.revokeToken.mutateAsync(), t('orchestrator.settings.token.revoked'))
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('orchestrator.name') }}</h2>
      <UiCardDescription>{{ t('orchestrator.settings.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-6">
      <div v-if="orchestrator.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-10" />
        <UiSkeleton class="h-40" />
      </div>
      <UiAlert
        v-else-if="orchestrator.status.value === 'error' && !orchestrator.data.value"
        variant="destructive"
        role="alert"
      >
        <UiAlertDescription>
          <p>{{ t(describeFailure(orchestrator.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="orchestrator.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <template v-else-if="orchestrator.data.value">
        <SelectField
          v-model="mode"
          :label="t('orchestrator.settings.mode')"
          :hint="t('orchestrator.settings.modeHint')"
          :options="modeOptions"
        />

        <SettingsOrchestratorModels :orchestrator="orchestrator.data.value" />
        <SettingsOrchestratorRules />

        <form novalidate class="flex flex-col items-start gap-3" @submit.prevent="saveMinutes">
          <TextField
            v-model="minutes"
            type="number"
            :min="5"
            :max="10080"
            :label="t('orchestrator.settings.noReaction')"
            :hint="t('orchestrator.settings.noReactionHint')"
            :error="minutesError"
            @update:model-value="touched = true"
          />
          <UiButton type="submit" variant="outline" size="sm" :disabled="busy">
            {{ t('orchestrator.settings.noReactionSave') }}
          </UiButton>
        </form>

        <section
          id="orchestrator-authority"
          :ref="revealAuthority"
          class="flex flex-col gap-3"
          :aria-label="t('orchestrator.settings.authority')"
        >
          <h3 class="text-sm font-semibold">{{ t('orchestrator.settings.authority') }}</h3>
          <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.authorityText') }}</p>
          <ul class="flex flex-col divide-y">
            <li
              v-for="item in orchestrator.data.value.authority"
              :key="item.key"
              class="flex flex-wrap items-center justify-between gap-2 py-2"
            >
              <span class="min-w-0 flex-1 basis-48 text-sm">{{ label('orchestrator.key', item.key) }}</span>
              <UiNativeSelect
                v-if="!item.fixed && item.allowed.length > 1"
                :model-value="item.mode"
                :aria-label="label('orchestrator.key', item.key)"
                :disabled="busy"
                @update:model-value="setAuthority(item.key, String($event))"
              >
                <UiNativeSelectOption v-for="value in item.allowed" :key="value" :value="value">
                  {{ label('orchestrator.authority', value) }}
                </UiNativeSelectOption>
              </UiNativeSelect>
              <span v-else class="text-sm text-muted-foreground">
                {{ t('orchestrator.settings.fixed', { mode: label('orchestrator.authority', item.mode) }) }}
              </span>
            </li>
          </ul>
          <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.person') }}</p>
        </section>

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
              <UiButton variant="outline" :disabled="busy" @click="replacing = true">
                {{ t('orchestrator.settings.token.replace') }}
              </UiButton>
              <UiButton variant="outline" :disabled="busy" @click="revoking = true">
                {{ t('orchestrator.settings.token.revoke') }}
              </UiButton>
            </template>
            <UiButton v-else :disabled="busy" @click="createToken">
              {{ t('orchestrator.settings.token.create') }}
            </UiButton>
          </div>
        </section>
        <NuxtLink
          :to="localePath('/orchestrator')"
          class="text-sm text-primary underline underline-offset-4"
          >{{ t('orchestrator.settings.log') }}</NuxtLink
        >
      </template>
    </UiCardContent>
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
  </UiCard>
</template>
