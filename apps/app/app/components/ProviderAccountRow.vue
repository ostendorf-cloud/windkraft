<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Copy } from '@lucide/vue'

// One account of a provider: its kind, its limits as bars, what it used, and the runners it is on with the
// sign-in state of each host. Putting it on a runner is one action. The sign-in itself stays on the host,
// except Codex, which signs in from the app.
const props = defineProps<{ account: Schemas['ProviderAccount']; runners: Schemas['Runner'][] }>()
const emit = defineEmits<{
  /** A choice of the menu, with its button for the focus after the dialog. */
  edit: [opener: HTMLElement]
  remove: [opener: HTMLElement]
  signIn: [runner: Schemas['Runner'], agentType: Schemas['AgentType'], account: string]
}>()

const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useAdminMutations()

const paused = computed(() => pausedUntil(props.account))
const usage = computed(() => ({
  today: tokens(props.account.usage.today_tokens),
  week: tokens(props.account.usage.week_tokens),
}))

function tokens(value: number): string {
  const short = shortTokens(value)
  return short.unit === ''
    ? format.number(short.amount)
    : t(`providers.tokens.${short.unit}`, { amount: format.number(short.amount) })
}

// Runners that can still take the account: not on it already.
const free = computed(() => {
  const on = new Set(props.account.runners.map((runner) => runner.runner_id))
  return props.runners.filter((runner) => !on.has(runner.id))
})
const chosen = ref('')
const busy = ref(false)
const replacing = ref<string | null>(null)
const replaceOpen = computed({
  get: () => replacing.value !== null,
  set: (value: boolean) => {
    if (!value) replacing.value = null
  },
})
const replacingName = computed(
  () => props.runners.find((runner) => runner.id === replacing.value)?.name ?? '',
)

async function attach(runnerId: string, replace = false) {
  busy.value = true
  try {
    await mutations.attachProviderAccount.mutateAsync({ name: props.account.name, runnerId, replace })
    notify.success(t('providers.account.attached'))
    chosen.value = ''
  } catch (error) {
    // A program with one login: ask before its account is replaced. The others take a further account,
    // and the server says why it refuses one.
    if (replace || !isReplaceConflict(error) || severalAccounts(props.account.provider)) notify.failure(error)
    else replacing.value = runnerId
  } finally {
    busy.value = false
  }
}

async function detach(runnerId: string) {
  try {
    await mutations.detachProviderAccount.mutateAsync({ name: props.account.name, runnerId })
    notify.success(t('providers.account.detached'))
  } catch (error) {
    notify.failure(error)
  }
}

async function copy(command: string) {
  try {
    await navigator.clipboard.writeText(command)
    notify.success(t('signIn.copied'))
  } catch {
    notify.error(t('signIn.copyFailed'))
  }
}

function missing(item: Schemas['ProviderAccountRunner']) {
  return programMissing(runnerOf(item.runner_id), item.agent_type, item.sign_in)
}

function runnerOf(id: string): Schemas['Runner'] | undefined {
  return props.runners.find((runner) => runner.id === id)
}

const badgeKey: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}
</script>

<template>
  <div class="flex flex-col gap-3 rounded-md border p-4" :data-testid="`provider-account-${account.name}`">
    <div class="flex flex-wrap items-center gap-2">
      <h3 class="min-w-0 font-mono font-semibold wrap-anywhere">{{ account.name }}</h3>
      <UiBadge variant="outline">{{ label('provider.billing', account.billing) }}</UiBadge>
      <UiBadge
        v-if="paused"
        variant="destructive"
        class="h-auto max-w-full text-left break-words whitespace-normal"
        >{{ t('providers.account.paused', { time: format.dateTime(paused) }) }}</UiBadge
      >
      <UiBadge
        v-else-if="account.blocked_by"
        variant="destructive"
        class="h-auto max-w-full text-left break-words whitespace-normal"
        >{{
          t('providers.account.blocked', { reason: label('provider.blocked', account.blocked_by) })
        }}</UiBadge
      >
      <div class="ml-auto">
        <RowMenu v-slot="{ choose }" :name="account.name">
          <UiDropdownMenuItem @select="choose((button) => emit('edit', button))">
            {{ t('providers.account.edit') }}
          </UiDropdownMenuItem>
          <UiDropdownMenuItem variant="destructive" @select="choose((button) => emit('remove', button))">
            {{ t('providers.account.remove') }}
          </UiDropdownMenuItem>
        </RowMenu>
      </div>
    </div>

    <div v-if="account.limits.length" class="flex flex-col gap-2">
      <ProviderLimitBar
        v-for="limit in account.limits"
        :key="limit.window"
        :limit="limit"
        :provider="account.provider"
        :reserve="account.reserve_percent"
      />
      <p class="text-xs text-muted-foreground">
        {{ t('providers.limit.observed', { time: format.relative(account.limits[0]?.observed_at) }) }}
      </p>
    </div>
    <p v-else class="text-sm text-muted-foreground">{{ t('providers.limit.unavailable.not_reported') }}</p>

    <p class="text-sm text-muted-foreground tabular-nums">
      {{ t('providers.account.usage', { today: usage.today, week: usage.week }) }}
    </p>

    <div class="flex flex-col gap-2">
      <h4 class="text-sm font-medium">{{ t('providers.account.runners') }}</h4>
      <p v-if="account.runners.length === 0" class="text-sm text-muted-foreground">
        {{ t('providers.account.noRunner') }}
      </p>
      <ul v-else class="flex flex-col gap-3">
        <li
          v-for="item in account.runners"
          :key="`${item.runner_id}-${item.agent_type}`"
          class="flex flex-col gap-2 text-sm"
          :data-testid="`account-runner-${item.runner_name}`"
        >
          <div class="flex flex-wrap items-center gap-2">
            <span class="min-w-0 font-medium wrap-anywhere">{{ item.runner_name }}</span>
            <UiBadge v-if="!missing(item)" :variant="signInVariant(signInBadge(item.sign_in))">{{
              t(badgeKey[signInBadge(item.sign_in)])
            }}</UiBadge>
            <UiButton
              v-if="
                !missing(item) &&
                !item.sign_in.checking &&
                !runnerOutdated(item.sign_in) &&
                signsInFromApp(item.agent_type) &&
                runnerOf(item.runner_id)
              "
              variant="outline"
              size="sm"
              :disabled="!runnerOf(item.runner_id)?.connected"
              @click="emit('signIn', runnerOf(item.runner_id)!, item.agent_type, account.name)"
              >{{
                item.sign_in.state === 'signed_in' ? t('runner.signIn.again') : t('runner.signIn.button')
              }}</UiButton
            >
            <UiButton
              variant="ghost"
              size="sm"
              :aria-label="t('providers.account.takeOff', { runner: item.runner_name })"
              @click="detach(item.runner_id)"
              >{{ t('providers.account.takeOffShort') }}</UiButton
            >
          </div>
          <MissingProgram v-if="missing(item)" :runner="runnerOf(item.runner_id)" :agent="item.agent_type" />
          <p v-else-if="item.sign_in.state === 'signed_out'">{{ t('signIn.wait') }}</p>
          <p
            v-if="!missing(item) && codexSignOut(item.agent_type, item.sign_in)"
            class="basis-full break-words"
            data-testid="codex-sign-out"
          >
            {{ t(codexSignOut(item.agent_type, item.sign_in)!) }}
          </p>
          <p v-if="runnerOutdated(item.sign_in)" data-testid="runner-outdated">
            {{ t('runner.signIn.outdated') }}
          </p>
          <div
            v-if="
              !missing(item) &&
              !item.sign_in.checking &&
              !runnerOutdated(item.sign_in) &&
              item.sign_in.state !== 'signed_in' &&
              item.sign_in_command &&
              !signsInFromApp(item.agent_type)
            "
            class="flex min-w-0 items-center gap-2"
          >
            <pre
              class="min-w-0 flex-1 whitespace-pre-wrap wrap-anywhere rounded-md bg-muted px-3 py-2 font-mono text-xs"
            ><code :data-testid="`sign-in-command-${item.runner_name}`">$ {{ item.sign_in_command }}</code></pre>
            <UiButton
              variant="outline"
              size="sm"
              :aria-label="t('providers.account.copyCommand', { runner: item.runner_name })"
              @click="copy(item.sign_in_command)"
            >
              <Copy />
              {{ t('signIn.copy') }}
            </UiButton>
          </div>
        </li>
      </ul>
    </div>

    <div v-if="free.length" class="flex min-w-0 flex-col items-start gap-2 sm:flex-row sm:items-end">
      <UiField class="max-w-full min-w-0 [&>[data-slot=native-select-wrapper]]:max-w-full">
        <UiFieldLabel :for="`put-${account.name}`">{{ t('providers.account.putOn') }}</UiFieldLabel>
        <UiNativeSelect :id="`put-${account.name}`" v-model="chosen">
          <UiNativeSelectOption value="">{{ t('providers.account.chooseRunner') }}</UiNativeSelectOption>
          <UiNativeSelectOption v-for="runner in free" :key="runner.id" :value="runner.id">{{
            runner.name
          }}</UiNativeSelectOption>
        </UiNativeSelect>
      </UiField>
      <UiButton
        variant="outline"
        class="shrink-0"
        :disabled="chosen === '' || busy"
        @click="attach(chosen)"
        >{{ t('providers.account.put') }}</UiButton
      >
    </div>

    <ConfirmDialog
      v-model:open="replaceOpen"
      :title="t('providers.account.replaceTitle', { runner: replacingName })"
      :description="t('providers.account.replaceText', { account: account.name })"
      :confirm-label="t('providers.account.replace')"
      :cancel-label="t('dialog.cancel')"
      @confirm="replacing && attach(replacing, true)"
    />
  </div>
</template>
