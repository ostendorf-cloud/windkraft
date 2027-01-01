<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronDown, ChevronRight, Copy } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// Accounts and sign-in of the runner of a host: what is still to do until it gets work. All of it is read
// from the server, so it survives a reload, and runner events refresh it.
const props = defineProps<{ runnerId: string }>()

const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const id = useId()

const runnerQuery = useRunnerQuery(() => props.runnerId)
const accountQuery = useProviderAccountsQuery()
const budgetQuery = useBudgetsQuery()
const queries = [runnerQuery, accountQuery, budgetQuery]
const runner = computed(() => runnerQuery.data.value ?? null)
const accounts = computed(() => accountQuery.data.value?.items ?? [])
const budgets = computed(() => budgetQuery.data.value ?? [])
const ready = computed(
  () => !!runner.value && !!accountQuery.data.value && budgetQuery.data.value !== undefined,
)
const failed = computed(() => queries.find((query) => query.status.value === 'error')?.error.value ?? null)
function retry() {
  for (const query of queries) void query.refetch()
}

const programs = computed(() => {
  const value = runner.value
  if (!value) return []
  return value.capacity.map((capacity) => {
    const state = programState(value, capacity, accounts.value)
    return { ...state, hints: state.missing.filter((reason) => reason !== 'notFound') }
  })
})
const missing = computed(() => (runner.value ? runnerMissing(runner.value) : []))
const result = computed(() => (runner.value ? verdict(runner.value, programs.value) : null))

// Open when the runner is not ready. After that only the person opens or closes it.
const open = ref<boolean | null>(null)
watch(
  () => (ready.value ? result.value : null),
  (value) => {
    if (value && open.value === null) open.value = value === 'checking' || value === 'notReady'
  },
  { immediate: true },
)

const verdictVariant = computed(() => {
  if (result.value === 'notReady') return 'destructive'
  return result.value === 'ready' ? 'secondary' : 'outline'
})

const badgeKey: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}

// The command is for the programs that sign in on the host, while their login does not do.
function command(program: ProgramState): string | null {
  const { sign_in: signIn, agent_type: agentType, sign_in_command: hostCommandOfAccount } = program.capacity
  if (signsInFromApp(agentType)) return null
  if (signIn.state === 'signed_in' && !program.missing.includes('signInKind')) return null
  return setupHostCommand(hostCommandOfAccount)
}

type Capacity = Schemas['RunnerCapacityState']

// A runner with several accounts of one program names the account in each of its blocks.
function several(type: Schemas['AgentType']): boolean {
  return (runner.value?.capacity.filter((item) => item.agent_type === type).length ?? 0) > 1
}

function blockId(capacity: Capacity): string {
  return several(capacity.agent_type) ? `${capacity.agent_type}-${capacity.account}` : capacity.agent_type
}

// Claude Code and Codex take a further account beside the one they have.
const furtherPrograms = computed(() => [
  ...new Set(
    (runner.value?.capacity ?? [])
      .filter((item) => item.account && severalAccounts(item.agent_type))
      .map((item) => item.agent_type),
  ),
])
const addingTo = ref<Schemas['AgentType'] | null>(null)
const addingCapacity = computed(() =>
  runner.value?.capacity.find((item) => item.agent_type === addingTo.value),
)

const signingIn = ref<Capacity | null>(null)
const signInOpen = computed({
  get: () => signingIn.value !== null,
  set: (value: boolean) => {
    if (!value) signingIn.value = null
  },
})
const askingAgain = ref<Capacity | null>(null)
const askAgainOpen = computed({
  get: () => askingAgain.value !== null,
  set: (value: boolean) => {
    if (!value) askingAgain.value = null
  },
})

function startSignIn(program: ProgramState) {
  // Signing in again replaces a login that works: ask first.
  if (program.capacity.sign_in.state === 'signed_in') askingAgain.value = program.capacity
  else signingIn.value = program.capacity
}

async function check() {
  try {
    await mutations.checkSignIn(props.runnerId)
    notify.success(t('runner.signIn.checking'))
  } catch (error) {
    notify.failure(error)
  }
}

async function enable() {
  if (!runner.value) return
  try {
    await mutations.replaceRunner.mutateAsync({
      id: runner.value.id,
      runner: runnerBody({ ...runnerValues(runner.value), enabled: true }),
    })
    notify.success(t('runner.resume.done'))
  } catch (error) {
    notify.failure(error)
  }
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    notify.success(t('host.key.copied'))
  } catch {
    notify.error(t('host.key.copyFailed'))
  }
}
</script>

<template>
  <section :aria-labelledby="`${id}-title`" class="flex min-w-0 flex-col gap-3" data-testid="host-runner">
    <div class="flex flex-wrap items-center gap-2">
      <h3 :id="`${id}-title`" class="text-sm font-medium">{{ t('host.runner.title') }}</h3>
      <UiBadge
        v-if="ready && result"
        :variant="verdictVariant"
        role="status"
        data-testid="host-runner-verdict"
        >{{ t(`host.runner.verdict.${result}`) }}</UiBadge
      >
      <UiButton
        v-if="ready"
        type="button"
        variant="ghost"
        size="sm"
        :aria-expanded="open === true"
        :aria-controls="`${id}-body`"
        @click="open = !open"
      >
        <component :is="open ? ChevronDown : ChevronRight" aria-hidden="true" />
        {{ open ? t('host.runner.hide') : t('host.runner.show') }}
      </UiButton>
    </div>

    <LoadError v-if="failed && !ready" :error="failed" @retry="retry" />
    <LoadingSkeleton v-else-if="!ready" :count="1" />

    <div v-else-if="runner" v-show="open" :id="`${id}-body`" class="flex min-w-0 flex-col gap-3 text-sm">
      <ul v-if="missing.length" class="flex flex-col gap-2" data-testid="host-runner-missing">
        <li v-for="reason in missing" :key="reason" class="wrap-anywhere">
          <template v-if="reason === 'disabled'">
            <p>{{ t('host.runner.missing.disabled') }}</p>
            <UiButton type="button" size="sm" class="mt-1" @click="enable">{{
              t('host.runner.enable')
            }}</UiButton>
          </template>
          <template v-else-if="reason === 'outsideHours'">
            <p>
              {{
                t('host.runner.missing.outsideHours', { time: format.dayTime(runner.outside_hours_until) })
              }}
            </p>
          </template>
          <template v-else-if="reason === 'notReady' && runner.not_ready">
            <p class="text-destructive">
              {{
                t('runner.notReady.since', {
                  time: format.dateTime(runner.not_ready.since),
                  reason: runner.not_ready.reason,
                })
              }}
            </p>
            <p>{{ t(`runner.notReady.advice.${runner.not_ready.cause}`) }}</p>
          </template>
          <p v-else-if="reason === 'refused' && runner.refused" class="text-destructive">
            {{
              t('runner.refused', {
                time: format.dateTime(runner.refused.until),
                reason: runner.refused.reason,
              })
            }}
          </p>
          <p v-else>{{ t(`host.runner.missing.${reason}`) }}</p>
        </li>
      </ul>
      <div v-if="runner.problems.length" data-testid="host-runner-problems">
        <p>{{ t('host.runner.problems') }}</p>
        <ul class="list-disc pl-5 wrap-anywhere text-muted-foreground">
          <li v-for="problem in runner.problems" :key="problem">{{ problem }}</li>
        </ul>
      </div>
      <p v-if="programs.length === 0">{{ t('host.runner.noPrograms') }}</p>

      <div
        v-for="program in programs"
        :key="`${program.capacity.agent_type}-${program.capacity.account}`"
        class="flex min-w-0 flex-col gap-3 rounded-md border p-3"
        :data-testid="`host-program-${blockId(program.capacity)}`"
      >
        <div class="flex flex-wrap items-center gap-2">
          <h4 class="min-w-0 font-medium wrap-anywhere">
            {{ t(`signIn.agent.${program.capacity.agent_type}`)
            }}<template v-if="several(program.capacity.agent_type)"
              >: {{ program.capacity.account }}</template
            >
          </h4>
          <UiBadge
            v-if="!program.missing.includes('notFound') && hasSignIn(program.capacity.agent_type)"
            :variant="signInVariant(signInBadge(program.capacity.sign_in))"
            data-testid="host-program-sign-in"
            >{{ t(badgeKey[signInBadge(program.capacity.sign_in)]) }}</UiBadge
          >
        </div>
        <ul v-if="program.hints.length" class="flex flex-col gap-1" data-testid="host-program-missing">
          <li v-for="reason in program.hints" :key="reason" class="wrap-anywhere">
            {{
              t(`host.runner.missing.${reason}`, {
                program: t(`signIn.agent.${program.capacity.agent_type}`),
              })
            }}
          </li>
        </ul>
        <MissingProgram
          v-if="program.missing.includes('notFound')"
          :runner="runner"
          :agent="program.capacity.agent_type"
        />
        <p v-else-if="program.capacity.sign_in.state === 'signed_out'">{{ t('signIn.wait') }}</p>
        <p v-else-if="runnerOutdated(program.capacity.sign_in)" data-testid="runner-outdated">
          {{ t('runner.signIn.outdated') }}
        </p>
        <p v-else-if="program.signIn === 'unknown'" class="text-muted-foreground">
          {{ t('host.runner.signInUnknown') }}
        </p>
        <p
          v-if="program.account && !program.account.public_projects"
          class="wrap-anywhere text-muted-foreground"
        >
          {{ t('host.runner.privateOnly', { account: program.account.name }) }}
        </p>

        <HostAccountForm
          :runner="runner"
          :capacity="program.capacity"
          :accounts="accounts"
          :budgets="budgets"
          :fixed="several(program.capacity.agent_type)"
        />

        <template
          v-if="
            !program.missing.includes('notFound') &&
            hasSignIn(program.capacity.agent_type) &&
            !runnerOutdated(program.capacity.sign_in)
          "
        >
          <p v-if="program.signIn === 'checking'" role="status">{{ t('host.runner.checking') }}</p>
          <template v-else>
            <div v-if="command(program)" class="flex min-w-0 flex-col gap-2">
              <p>{{ t('host.runner.command') }}</p>
              <div class="flex flex-wrap items-center gap-2">
                <code class="min-w-0 grow basis-60 rounded bg-muted px-2 py-1 font-mono break-all">{{
                  command(program)
                }}</code>
                <UiButton type="button" variant="outline" size="sm" @click="copy(command(program)!)">
                  <Copy aria-hidden="true" />
                  {{ t('host.setup.copyCommand') }}
                </UiButton>
              </div>
            </div>
            <div class="flex flex-wrap gap-2">
              <UiButton
                v-if="signsInFromApp(program.capacity.agent_type)"
                type="button"
                variant="outline"
                size="sm"
                :disabled="!runner.connected"
                @click="startSignIn(program)"
                >{{
                  program.capacity.sign_in.state === 'signed_in'
                    ? t('runner.signIn.again')
                    : t('runner.signIn.button')
                }}</UiButton
              >
              <UiButton
                type="button"
                variant="ghost"
                size="sm"
                :disabled="!runner.connected"
                @click="check"
                >{{ t('runner.signIn.check') }}</UiButton
              >
            </div>
          </template>
        </template>
      </div>
      <template v-for="type in furtherPrograms" :key="type">
        <UiButton
          v-if="addingTo !== type"
          type="button"
          variant="outline"
          size="sm"
          class="h-auto max-w-full self-start text-left whitespace-normal"
          @click="addingTo = type"
          >{{ t('host.runner.account.addAnother', { program: t(`signIn.agent.${type}`) }) }}</UiButton
        >
        <div
          v-else-if="addingCapacity"
          class="flex min-w-0 flex-col gap-3 rounded-md border p-3"
          :data-testid="`host-add-account-${type}`"
        >
          <HostAccountForm
            :runner="runner"
            :capacity="addingCapacity"
            :accounts="accounts"
            :budgets="budgets"
            adding
            @close="addingTo = null"
          />
        </div>
      </template>
    </div>

    <SignInDialog
      v-if="signingIn && runner"
      :key="`${signingIn.agent_type}-${signingIn.account}`"
      v-model:open="signInOpen"
      :runner="runner"
      :agent-type="signingIn.agent_type"
      :account="signingIn.account"
    />
    <ConfirmDialog
      v-model:open="askAgainOpen"
      :title="
        t('runner.signIn.againTitle', {
          agent: askingAgain ? t(`signIn.agent.${askingAgain.agent_type}`) : '',
        })
      "
      :description="t('runner.signIn.againText')"
      :confirm-label="t('runner.signIn.again')"
      :cancel-label="t('dialog.cancel')"
      :destructive="false"
      @confirm="askingAgain && (signingIn = askingAgain)"
    />
  </section>
</template>
