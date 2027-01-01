<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The registered runners: the first view of Runners.

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const { $settings } = useNuxtApp()

const { query, items } = useRunnerListQuery()
const status = useViewState(query, () => items.value.length)

type Runner = Schemas['Runner']

const liveRuns = useLiveRuns()
// The sum over all runners: only true once every page of them is there.
const inUse = computed(() => {
  if (query.hasNextPage.value || !items.value.length) return ''
  const { used, slots } = slotTotals(
    items.value.flatMap((runner) => programRows(runner, liveRuns.of(runner.id))),
  )
  if (slots === 0) return t('runners.noSlots')
  return t('runners.slotsInUse', { used: used ?? t('runners.metrics.unknown'), n: slots }, slots)
})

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
interface SignInTarget {
  runner: Runner
  agentType: Schemas['AgentType']
  account: string | null
}

const signingIn = ref<SignInTarget | null>(null)
const signInOpen = computed({
  get: () => signingIn.value !== null,
  set: (value: boolean) => {
    if (!value) signingIn.value = null
  },
})
const helping = ref<(SignInTarget & { command: string | null }) | null>(null)
const helpOpen = computed({
  get: () => helping.value !== null,
  set: (value: boolean) => {
    if (!value) helping.value = null
  },
})
const askingAgain = ref<SignInTarget | null>(null)
const askAgainOpen = computed({
  get: () => askingAgain.value !== null,
  set: (value: boolean) => {
    if (!value) askingAgain.value = null
  },
})

async function check(runner: Runner) {
  try {
    await mutations.checkSignIn(runner.id)
    notify.success(t('runner.signIn.checking'))
  } catch (error) {
    notify.failure(error)
  }
}

function startSignIn(runner: Runner, row: ProgramRow) {
  const target = { runner, agentType: row.agentType, account: row.account }
  // Signing in again replaces a login that works: ask first.
  if (row.signIn.state === 'signed_in') askingAgain.value = target
  else signingIn.value = target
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
    notify.success(enabled ? t('runner.resume.done') : t('runner.pause.done'))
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

// The dialogs that the menu of a card or New runner starts.
const remember = useOpener(
  () =>
    creating.value ||
    metricsOpen.value ||
    editOpen.value ||
    rotateOpen.value ||
    deleteOpen.value ||
    tokenOpen.value,
)
function openDialog(runner: Runner, kind: 'metrics' | 'edit' | 'rotate' | 'remove', button: HTMLElement) {
  remember(button)
  const target = { metrics: showingMetrics, edit: editing, rotate: rotating, remove: deleting }[kind]
  target.value = runner
}
function createRunner(event: MouseEvent) {
  remember(event.currentTarget as HTMLElement)
  creating.value = true
}

const startCommand = computed(() => `runner run --server ${$settings.api_url} --token-file /path/to/token`)
</script>

<template>
  <ViewFrame
    :title="t('nav.runners')"
    :status="status"
    shape="cards"
    :error="query.error.value"
    :empty-title="t('runners.empty.title')"
    :empty-text="t('runners.empty.text')"
    @retry="query.refetch()"
  >
    <template #skeleton>
      <LoadingSkeleton shape="cards" grid="grid-cols-1 lg:grid-cols-2" :count="2" />
    </template>
    <template v-if="inUse" #subtitle
      ><span data-testid="runners-in-use">{{ inUse }}</span></template
    >
    <template #intro><slot name="tabs" /></template>
    <template #action>
      <UiButton @click="createRunner">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="createRunner">
        <Plus />
        {{ t('runner.create.button') }}
      </UiButton>
    </template>

    <ul class="grid items-start gap-4.5 @4xl/page-frame:grid-cols-2">
      <li v-for="runner in items" :key="runner.id" class="min-w-0">
        <RunnerCard
          :runner="runner"
          :live-runs="liveRuns.of(runner.id)"
          @enable="setEnabled(runner, $event)"
          @dialog="(kind, button) => openDialog(runner, kind, button)"
          @check="check(runner)"
          @sign-in="startSignIn(runner, $event)"
          @help="
            helping = {
              runner,
              agentType: $event.agentType,
              account: $event.account,
              command: $event.command,
            }
          "
        />
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />

    <DisclosureSection :title="t('runner.start.title')" level="h2" data-testid="runner-start">
      <div class="flex max-w-3xl flex-col gap-3">
        <p class="text-sm text-muted-foreground">{{ t('runner.start.text') }}</p>
        <pre
          class="whitespace-pre-wrap wrap-anywhere rounded-md bg-muted p-3 font-mono text-sm"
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
      </div>
    </DisclosureSection>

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
        :key="`${signingIn.runner.id}-${signingIn.agentType}-${signingIn.account}`"
        v-model:open="signInOpen"
        :runner="signingIn.runner"
        :agent-type="signingIn.agentType"
        :account="signingIn.account"
      />
      <SignInHelpDialog
        v-if="helping"
        :key="`${helping.runner.id}-${helping.agentType}-${helping.account}`"
        v-model:open="helpOpen"
        :runner="helping.runner"
        :agent-type="helping.agentType"
        :account="helping.account"
        :command="helping.command"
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
