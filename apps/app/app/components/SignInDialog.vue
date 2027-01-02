<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy, ExternalLink } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

// Signs in to an agent program on the host of a runner. The runner starts the sign-in command of the
// program and the server hands on the link and the one-time code it prints. The person enters the code at
// the vendor: nothing goes back through windkraft. Link and code live in this dialog and in the query of
// the sign-in, and the dialog drops them when it closes.
const props = defineProps<{
  runner: Schemas['Runner']
  agentType: Schemas['AgentType']
  /** The account to sign in. Without one, the account with the default login. */
  account?: string | null
}>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()

const signInId = ref<string | null>(null)
const startFailure = ref<unknown>(null)
// A refusal says why. Otherwise the usual cause is a runner that is away.
const startFailureText = computed(() => {
  const error = startFailure.value
  if (error instanceof ApiError && error.code === 'program_missing')
    return t('signIn.installFirst', { agent: agentName.value })
  if (error instanceof ApiError && error.code === 'validation_failed') return t('signIn.unsupported')
  const refused = error instanceof ApiError && (error.code === 'conflict' || error.code === 'invalid_state')
  return refused && error.problem?.detail ? failureText(error, t) : t('signIn.startFailed')
})
const busy = ref(false)
const now = ref(Date.now())
let ticker: ReturnType<typeof setInterval> | undefined

const query = useSignInQuery(
  () => props.runner.id,
  () => signInId.value,
)
/** Why the last read of the sign-in failed. */
const readFailure = computed(() => (signInId.value ? query.error.value : null))
// The server keeps sign-ins in memory, so a restart loses them. Its link and code are of no use then.
const lost = computed(() => readFailure.value instanceof ApiError && readFailure.value.status === 404)
const signIn = computed(() => (signInId.value && !lost.value ? (query.data.value ?? null) : null))
const active = computed(() => !!signIn.value && !signInEnded(signIn.value.state))
const left = computed(() => (signIn.value ? secondsLeft(signIn.value.expires_at, now.value) : 0))
const agentName = computed(() => t(`signIn.agent.${props.agentType}`))
// The account is named when the runner has several of the program.
const title = computed(() => {
  const params = { agent: agentName.value, runner: props.runner.name, account: props.account }
  const several = props.runner.capacity.filter((item) => item.agent_type === props.agentType).length > 1
  return several && props.account ? t('signIn.titleAccount', params) : t('signIn.title', params)
})

// Every start and every end of the dialog is a new attempt. A late answer of an earlier one changes nothing.
let attempt = 0

async function begin() {
  const mine = ++attempt
  const runnerId = props.runner.id
  signInId.value = null
  startFailure.value = null
  busy.value = true
  try {
    const { id } = await mutations.startSignIn(runnerId, props.agentType, props.account)
    if (mine === attempt) signInId.value = id
    // The dialog closed before the server answered: the sign-in ends here.
    else void mutations.cancelSignIn(runnerId, id).catch(() => undefined)
  } catch (error) {
    if (mine === attempt) startFailure.value = error
  } finally {
    if (mine === attempt) busy.value = false
  }
}

async function cancel() {
  const id = signInId.value
  if (!id || busy.value) return
  const mine = attempt
  busy.value = true
  try {
    await mutations.cancelSignIn(props.runner.id, id)
  } catch (error) {
    notify.failure(error)
  } finally {
    if (mine === attempt) busy.value = false
  }
}

/** A sign-in that may still run ends with the dialog, and the code goes with it. */
function end() {
  attempt += 1
  busy.value = false
  const id = signInId.value
  // Without fetched data the sign-in can still run, so only a known end keeps it from being canceled.
  const over = lost.value || (!!signIn.value && signInEnded(signIn.value.state))
  if (!id || over) return
  signInId.value = null
  void mutations.cancelSignIn(props.runner.id, id).catch(() => undefined)
}

function retry() {
  // A lost sign-in cannot come back. Any other one may still run, and a second start would be refused.
  if (lost.value) void begin()
  else void query.refetch()
}

watch(
  open,
  (isOpen) => {
    clearInterval(ticker)
    if (isOpen) {
      now.value = Date.now()
      ticker = setInterval(() => (now.value = Date.now()), 1000)
      void begin()
    } else {
      end()
    }
  },
  { immediate: true },
)
// The page unmounts the dialog when it closes, so the watch above may never see `false`.
onBeforeUnmount(() => {
  clearInterval(ticker)
  end()
})

// A sign-in that worked closes the dialog and asks the runner for its new state.
watch(
  () => signIn.value?.state,
  (state) => {
    if (state !== 'succeeded') return
    notify.success(t('signIn.done', { agent: agentName.value }))
    void mutations.checkSignIn(props.runner.id)
    open.value = false
  },
)

async function copy(code: string) {
  try {
    await navigator.clipboard.writeText(code)
    notify.success(t('signIn.copied'))
  } catch {
    notify.error(t('signIn.copyFailed'))
  }
}

const endText = computed(() => {
  const state = signIn.value?.state
  if (!state || state === 'starting' || state === 'waiting' || state === 'succeeded') return ''
  const reason = signIn.value?.reason
  if (reason === 'program_missing') return t('signIn.installFirst', { agent: agentName.value })
  if (reason === 'start_failed') return t('signIn.startFailed')
  if (state === 'failed' && reason === 'no_prompt')
    return t('signIn.end.noPrompt', { agent: agentName.value })
  if (state === 'failed' && reason === 'runner_disconnected') return t('signIn.end.disconnected')
  return t(`signIn.end.${state}`)
})
</script>

<template>
  <UiDialog v-model:open="open">
    <UiDialogContent class="sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle class="wrap-anywhere">{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ t('signIn.description', { agent: agentName }) }}</UiDialogDescription>
      </UiDialogHeader>

      <UiAlert v-if="startFailure" variant="destructive" role="alert">
        <UiAlertDescription class="wrap-anywhere">{{ startFailureText }}</UiAlertDescription>
      </UiAlert>

      <LoadError
        v-if="!startFailure && readFailure"
        :error="readFailure"
        :text="lost ? t('signIn.lost') : undefined"
        @retry="retry"
      />

      <p
        v-if="!startFailure && !readFailure && (busy || !signIn || signIn.state === 'starting')"
        role="status"
        class="text-sm"
      >
        {{ t('signIn.starting', { agent: agentName }) }}
      </p>

      <div
        v-else-if="!startFailure && signIn?.state === 'waiting' && signIn.url && signIn.user_code"
        class="flex flex-col gap-4"
      >
        <ol class="list-decimal space-y-3 pl-5 text-sm">
          <li>
            {{ t('signIn.step.open') }}
            <a
              :href="signIn.url"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 break-all text-primary underline underline-offset-4"
              data-testid="sign-in-link"
            >
              {{ signIn.url }}
              <ExternalLink class="size-3.5" aria-hidden="true" />
            </a>
          </li>
          <li>{{ t('signIn.step.enter') }}</li>
        </ol>
        <UiField>
          <UiFieldLabel for="sign-in-code">{{ t('signIn.code') }}</UiFieldLabel>
          <div class="flex gap-2">
            <UiInput
              id="sign-in-code"
              :model-value="signIn.user_code"
              readonly
              class="font-mono text-lg tracking-widest"
              data-testid="sign-in-code"
              @focus="($event.target as HTMLInputElement).select()"
            />
            <UiButton type="button" variant="outline" @click="copy(signIn.user_code)">
              <Copy />
              {{ t('signIn.copy') }}
            </UiButton>
          </div>
        </UiField>
        <UiAlert role="note">
          <UiAlertDescription>{{ t('signIn.warning') }}</UiAlertDescription>
        </UiAlert>
        <p class="text-sm text-muted-foreground" role="timer" data-testid="sign-in-left">
          {{ t('signIn.left', { time: clock(left) }) }}
        </p>
      </div>

      <UiAlert v-else-if="endText" role="status">
        <UiAlertDescription>{{ endText }}</UiAlertDescription>
      </UiAlert>

      <UiDialogFooter>
        <PendingButton v-if="active" type="button" variant="outline" :pending="busy" @click="cancel">
          {{ t('dialog.cancel') }}
        </PendingButton>
        <UiButton v-else type="button" variant="outline" @click="open = false">{{
          t('signIn.close')
        }}</UiButton>
      </UiDialogFooter>
    </UiDialogContent>
  </UiDialog>
</template>
