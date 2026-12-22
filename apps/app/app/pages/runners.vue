<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()
const { $settings } = useNuxtApp()
useHead({ title: () => t('nav.runners') })

const { query, items } = useRunnerListQuery()
const status = useViewState(query, () => items.value.length)

type Runner = Schemas['Runner']
function stateLabel(runner: Runner): string {
  if (!runner.enabled) return t('runners.state.disabled')
  if (runner.not_ready) return t('runners.state.notReady')
  return runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
}
function variant(runner: Runner) {
  if (!runner.enabled) return 'outline'
  return runner.connected && !runner.not_ready ? 'secondary' : 'destructive'
}

function refusal(runner: Runner): { reason: string; until: string } | null {
  const refused = runner.refused
  if (!refused || new Date(refused.until).getTime() <= Date.now()) return null
  return refused
}

// The latest host metrics as one line. A value the runner could not read shows a dash.
function metricsLine(runner: Runner): string {
  const view = metricsLineView(runner.metrics)
  if (!view) return ''
  const unknown = t('runners.metrics.unknown')
  const orDash = <T,>(value: T | null, show: (v: T) => string) => (value === null ? unknown : show(value))
  return t('runners.metrics.line', {
    cpu: orDash(view.cpuPercent, format.percent),
    ramUsed: orDash(view.memoryUsedGb, format.gigabytes),
    ramTotal: orDash(view.memoryTotalGb, format.gigabytes),
    diskUsed: orDash(view.diskUsedGb, format.gigabytes),
    diskTotal: orDash(view.diskTotalGb, format.gigabytes),
    uptime: orDash(view.uptimeSeconds, format.duration),
  })
}

const creating = ref(false)
const showingMetrics = ref<Runner | null>(null)
const metricsOpen = computed({
  get: () => showingMetrics.value !== null,
  set: (value: boolean) => {
    if (!value) showingMetrics.value = null
  },
})
const editing = ref<Runner | null>(null)
const editOpen = computed({
  get: () => editing.value !== null,
  set: (value: boolean) => {
    if (!value) editing.value = null
  },
})
const rotating = ref<Runner | null>(null)
const rotateOpen = computed({
  get: () => rotating.value !== null,
  set: (value: boolean) => {
    if (!value) rotating.value = null
  },
})
const busy = ref(false)
const deleting = ref<Runner | null>(null)
const deleteOpen = computed({
  get: () => deleting.value !== null,
  set: (value: boolean) => {
    if (!value) deleting.value = null
  },
})

// The sign-in of an agent program on a host: Codex signs in from the app, the others show a command.
const signingIn = ref<{ runner: Runner; agentType: Schemas['AgentType'] } | null>(null)
const signInOpen = computed({
  get: () => signingIn.value !== null,
  set: (value: boolean) => {
    if (!value) signingIn.value = null
  },
})
const helping = ref<{ runner: Runner; agentType: Schemas['AgentType'] } | null>(null)
const helpOpen = computed({
  get: () => helping.value !== null,
  set: (value: boolean) => {
    if (!value) helping.value = null
  },
})
const askingAgain = ref<{ runner: Runner; agentType: Schemas['AgentType'] } | null>(null)
const askAgainOpen = computed({
  get: () => askingAgain.value !== null,
  set: (value: boolean) => {
    if (!value) askingAgain.value = null
  },
})

const badgeKey: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}

async function check(runner: Runner) {
  try {
    await mutations.checkSignIn(runner.id)
    notify.success(t('runner.signIn.checking'))
  } catch (error) {
    notify.failure(error)
  }
}

// An agent type with no login of its own shows no badge: there is nothing to sign in to.
function hasLogin(type: Schemas['AgentType']): boolean {
  return type !== 'opencode'
}

function startSignIn(
  runner: Runner,
  agentType: Schemas['AgentType'],
  state: Schemas['RunnerSignIn']['state'],
) {
  // Signing in again replaces a login that works: ask first.
  if (state === 'signed_in') askingAgain.value = { runner, agentType }
  else signingIn.value = { runner, agentType }
}

// The token is shown once. It is held here until the dialog closes, then it is gone.
const token = ref('')
const tokenTitle = ref('')
const tokenOpen = computed({
  get: () => token.value !== '',
  set: (value: boolean) => {
    if (!value) token.value = ''
  },
})

function showToken(value: string, title: string) {
  tokenTitle.value = title
  token.value = value
}

async function setEnabled(runner: Runner, enabled: boolean) {
  try {
    await mutations.replaceRunner.mutateAsync({
      id: runner.id,
      runner: runnerBody({ ...runnerValues(runner), enabled }),
    })
    notify.success(enabled ? t('runner.enable.done') : t('runner.disable.done'))
  } catch (error) {
    notify.failure(error)
  }
}

async function rotate(runner: Runner) {
  busy.value = true
  try {
    const result = await mutations.rotateToken(runner.id)
    showToken(result.token, t('runner.rotate.tokenTitle', { name: runner.name }))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

const startCommand = computed(() => `runner run --server ${$settings.api_url} --token-file /path/to/token`)
</script>

<template>
  <ViewFrame
    :title="t('nav.runners')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('runners.empty.title')"
    :empty-text="t('runners.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>

    <ul class="flex flex-col gap-2">
      <li v-for="runner in items" :key="runner.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent class="min-w-0">
            <UiItemTitle class="line-clamp-none w-full min-w-0 flex-wrap">
              <span class="min-w-0 wrap-anywhere">{{ runner.name }}</span>
              <UiBadge :variant="variant(runner)">{{ stateLabel(runner) }}</UiBadge>
            </UiItemTitle>
            <UiItemDescription class="line-clamp-none">
              <NuxtLink :to="localePath('/providers')" class="underline underline-offset-4">{{
                t('runners.providersLink')
              }}</NuxtLink>
              <template v-if="runner.last_seen_at">
                · {{ t('runners.lastSeen', { time: format.relative(runner.last_seen_at) }) }}
              </template>
              <template v-if="runner.version">
                · {{ t('runner.version', { version: runner.version }) }}</template
              >
            </UiItemDescription>
            <p class="text-sm text-muted-foreground">
              {{
                t('runner.agentTypes', { types: (runner.agent_types ?? []).join(', ') || t('runner.none') })
              }}
            </p>
            <RunnerAccounts v-if="runner.capacity.length" :capacity="runner.capacity" slots />
            <p v-else class="text-sm text-muted-foreground">{{ t('runner.noCapacity') }}</p>
            <ul
              class="flex flex-col gap-2"
              :aria-label="t('runner.signIn.list')"
              data-testid="runner-sign-in"
            >
              <template v-for="item in runner.capacity" :key="item.agent_type">
                <li v-if="hasLogin(item.agent_type)" class="flex flex-wrap items-center gap-2 text-sm">
                  <span class="font-medium">{{ t(`signIn.agent.${item.agent_type}`) }}</span>
                  <UiBadge
                    :variant="signInVariant(signInBadge(item.sign_in))"
                    :data-testid="`sign-in-${item.agent_type}`"
                    >{{ t(badgeKey[signInBadge(item.sign_in)]) }}</UiBadge
                  >
                  <UiBadge
                    v-if="signInEnd(item.sign_in)"
                    :variant="signInEnd(item.sign_in)?.warn ? 'destructive' : 'outline'"
                    >{{
                      t('runner.signIn.ends', { date: format.date(signInEnd(item.sign_in)?.at) })
                    }}</UiBadge
                  >
                  <UiButton
                    v-if="signsInFromApp(item.agent_type)"
                    variant="outline"
                    size="sm"
                    :disabled="!runner.connected"
                    @click="startSignIn(runner, item.agent_type, item.sign_in.state)"
                    >{{
                      item.sign_in.state === 'signed_in'
                        ? t('runner.signIn.again')
                        : t('runner.signIn.button')
                    }}</UiButton
                  >
                  <UiButton
                    v-else-if="hostCommand(item.agent_type)"
                    variant="outline"
                    size="sm"
                    @click="helping = { runner, agentType: item.agent_type }"
                    >{{ t('runner.signIn.how') }}</UiButton
                  >
                  <UiButton variant="ghost" size="sm" :disabled="!runner.connected" @click="check(runner)">{{
                    t('runner.signIn.check')
                  }}</UiButton>
                </li>
              </template>
            </ul>
            <p v-if="runner.metrics" class="text-sm text-muted-foreground" data-testid="runner-metrics">
              {{ metricsLine(runner) }}
            </p>
            <div
              v-if="runner.not_ready"
              class="flex min-w-0 flex-col gap-1 text-sm wrap-anywhere"
              data-testid="runner-not-ready"
            >
              <p class="text-destructive">
                {{
                  t('runner.notReady.since', {
                    time: format.dateTime(runner.not_ready.since),
                    reason: runner.not_ready.reason,
                  })
                }}
              </p>
              <p>{{ t(`runner.notReady.advice.${runner.not_ready.cause}`) }}</p>
            </div>
            <p v-if="refusal(runner)" class="text-sm text-destructive" data-testid="runner-refused">
              {{
                t('runner.refused', {
                  time: format.dateTime(refusal(runner)?.until),
                  reason: refusal(runner)?.reason,
                })
              }}
            </p>
            <ul
              v-if="runner.problems.length"
              class="text-sm text-destructive"
              :aria-label="t('runner.problems')"
            >
              <li v-for="problem in runner.problems" :key="problem">{{ problem }}</li>
            </ul>
            <p
              v-if="runner.enabled"
              :id="`runner-delete-hint-${runner.id}`"
              class="text-sm text-muted-foreground"
            >
              {{ t('runner.delete.hint') }}
            </p>
          </UiItemContent>
          <UiItemActions class="flex-wrap">
            <UiField orientation="horizontal" class="w-auto">
              <UiSwitch
                :id="`runner-enabled-${runner.id}`"
                :model-value="runner.enabled"
                @update:model-value="setEnabled(runner, $event === true)"
              />
              <UiFieldLabel :for="`runner-enabled-${runner.id}`">{{
                t('runner.field.enabled')
              }}</UiFieldLabel>
            </UiField>
            <UiButton v-if="runner.metrics" variant="outline" size="sm" @click="showingMetrics = runner">{{
              t('runner.metrics.button')
            }}</UiButton>
            <UiButton variant="outline" size="sm" @click="editing = runner">{{
              t('runner.edit.button')
            }}</UiButton>
            <UiButton variant="outline" size="sm" @click="rotating = runner">{{
              t('runner.rotate.button')
            }}</UiButton>
            <UiButton
              variant="outline"
              size="sm"
              :disabled="runner.enabled"
              :aria-describedby="runner.enabled ? `runner-delete-hint-${runner.id}` : undefined"
              @click="deleting = runner"
              >{{ t('runner.delete.button') }}</UiButton
            >
          </UiItemActions>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />

    <UiCard>
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('runner.start.title') }}</h2>
        <UiCardDescription>{{ t('runner.start.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent class="flex flex-col gap-3">
        <pre
          class="overflow-x-auto rounded-md bg-muted p-3 font-mono text-sm"
        ><code>{{ startCommand }}</code></pre>
        <p>
          <a
            :href="runnerGuideUrl($settings.docs_url)"
            target="_blank"
            rel="noopener noreferrer"
            class="text-sm text-primary underline underline-offset-4"
          >
            {{ t('runner.start.docs') }}
          </a>
        </p>
      </UiCardContent>
    </UiCard>

    <template #dialogs>
      <RunnerDialog v-model:open="creating" @created="showToken($event, t('runner.create.tokenTitle'))" />
      <RunnerMetricsDialog
        v-if="showingMetrics"
        :key="showingMetrics.id"
        v-model:open="metricsOpen"
        :runner="showingMetrics"
      />
      <RunnerDialog v-if="editing" :key="editing.id" v-model:open="editOpen" :runner="editing" />
      <ConfirmDialog
        v-model:open="rotateOpen"
        :title="t('runner.rotate.title', { name: rotating?.name ?? '' })"
        :description="t('runner.rotate.lost')"
        :confirm-label="t('runner.rotate.confirm')"
        :cancel-label="t('dialog.cancel')"
        :busy="busy"
        @confirm="rotating && rotate(rotating)"
      />
      <RunnerDeleteDialog v-if="deleting" :key="deleting.id" v-model:open="deleteOpen" :runner="deleting" />
      <SignInDialog
        v-if="signingIn"
        :key="`${signingIn.runner.id}-${signingIn.agentType}`"
        v-model:open="signInOpen"
        :runner="signingIn.runner"
        :agent-type="signingIn.agentType"
      />
      <SignInHelpDialog
        v-if="helping"
        :key="`${helping.runner.id}-${helping.agentType}`"
        v-model:open="helpOpen"
        :runner="helping.runner"
        :agent-type="helping.agentType"
        @check="check(helping.runner)"
      />
      <ConfirmDialog
        v-model:open="askAgainOpen"
        :title="
          t('runner.signIn.againTitle', {
            agent: askingAgain ? t(`signIn.agent.${askingAgain.agentType}`) : '',
          })
        "
        :description="t('runner.signIn.againText')"
        :confirm-label="t('runner.signIn.again')"
        :cancel-label="t('dialog.cancel')"
        :destructive="false"
        @confirm="askingAgain && (signingIn = askingAgain)"
      />
      <TokenDialog v-model:open="tokenOpen" :token="token" :title="tokenTitle" />
    </template>
  </ViewFrame>
</template>
