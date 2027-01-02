<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The account of one program of a runner: choose one or add one, with its kind and its budget where those are
// missing. One button saves everything, in this order: the account, the budget, the runner. A step that fails
// keeps the block open, and saving again goes on from there.
const props = defineProps<{
  runner: Schemas['Runner']
  capacity: Schemas['RunnerCapacityState']
  accounts: Schemas['ProviderAccount'][]
  budgets: Schemas['Budget'][]
  /** The account of the capacity is not chosen here: the runner has several of this program. */
  fixed?: boolean
  /** The form adds a further account beside those of the program. */
  adding?: boolean
}>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const budgetQuery = useBudgetsQuery()

const agentType = computed(() => props.capacity.agent_type)
const program = computed(() => t(`signIn.agent.${agentType.value}`))

// The account this form added, until the list of the accounts has it.
const created = ref<Schemas['ProviderAccount'] | null>(null)
const options = computed(() => {
  const known = accountOptions(agentType.value, props.accounts)
  const added = created.value
  // A further account is one the runner does not have yet.
  if (props.adding) {
    const on = new Set(props.runner.capacity.map((item) => item.account))
    return [
      ...known.filter((account) => !on.has(account.name)),
      ...(added && !known.some((account) => account.name === added.name) ? [added] : []),
    ]
  }
  return added && !known.some((account) => account.name === added.name) ? [...known, added] : known
})

// The choice follows the server until the person makes one.
const picked = ref<string | null>(null)
const selected = computed({
  get: () => picked.value ?? (props.adding ? newAccount : preselectAccount(props.capacity, options.value)),
  set: (value: string) => {
    picked.value = value
    errors.value = {}
  },
})
const choices = computed(() => [
  ...(selected.value === '' ? [{ value: '', label: t('host.runner.account.choose') }] : []),
  ...options.value.map((account) => ({ value: account.name, label: account.name })),
  { value: newAccount, label: t('host.runner.account.new') },
])

const isNew = computed(() => selected.value === newAccount)
const chosen = computed(() => options.value.find((account) => account.name === selected.value) ?? null)
const current = computed(() =>
  props.adding ? null : (props.accounts.find((account) => account.name === props.capacity.account) ?? null),
)

const values = ref<ProviderValues>(providerValues())
const kind = ref<Schemas['ProviderBilling']>('subscription')
const daily = ref('')
const monthly = ref('')

const askKind = computed(() => chosen.value?.billing === 'unknown')
const billing = computed<Schemas['ProviderBilling']>(() => {
  if (isNew.value) return values.value.billing
  if (!chosen.value) return 'unknown'
  return askKind.value ? kind.value : chosen.value.billing
})
const name = computed(() => (isNew.value ? values.value.name.trim() : selected.value))
const askBudget = computed(() => needsBudget(billing.value, name.value, props.budgets))

// An account with its kind and its budget needs nothing here: the block shows its name.
const changing = ref(false)
const settled = computed(
  () =>
    !!current.value &&
    current.value.billing !== 'unknown' &&
    !needsBudget(current.value.billing, current.value.name, props.budgets),
)
const open = computed(() => !settled.value || changing.value)

const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)
// What is saved of a save that did not finish.
const done = ref<string[]>([])
const replaceOpen = ref(false)

function reset() {
  picked.value = null
  created.value = null
  changing.value = false
  values.value = providerValues()
  kind.value = 'subscription'
  daily.value = ''
  monthly.value = ''
  errors.value = {}
  failure.value = null
  done.value = []
  emit('close')
}

function invalid(): boolean {
  const found: FormErrors = {}
  if (selected.value === '') found.account = 'errors.field.required'
  if (isNew.value) {
    Object.assign(
      found,
      validateProvider(
        values.value,
        props.accounts.map((account) => account.name),
      ),
    )
  }
  if (askBudget.value) {
    // The name is checked above, so only the amounts are judged here.
    const { problem } = budgetsWith([], 'account', { daily: daily.value, monthly: monthly.value })
    if (problem) found[problem === 'monthly' ? 'monthly' : 'daily'] = `settings.budgets.problem.${problem}`
  }
  errors.value = found
  return Object.keys(found).length > 0
}

function failed(error: unknown) {
  errors.value = { ...describeFailure(error).fields }
  failure.value = [...done.value, t('host.runner.account.failed', { reason: failureText(error, t) })].join(
    ' ',
  )
}

async function attach(account: string, replace: boolean) {
  await mutations.attachProviderAccount.mutateAsync({ name: account, runnerId: props.runner.id, replace })
  notify.success(t('host.runner.account.saved'))
  reset()
}

async function save() {
  if (busy.value) return
  failure.value = null
  if (invalid()) return
  busy.value = true
  try {
    let account = selected.value
    if (isNew.value) {
      created.value = await mutations.createProviderAccount.mutateAsync(
        providerCreateBody(agentType.value, values.value),
      )
      account = created.value.name
      picked.value = account
      done.value.push(t('host.runner.account.created', { name: account }))
    } else if (askKind.value) {
      await mutations.updateProviderAccount.mutateAsync({ name: account, changes: { billing: kind.value } })
      done.value.push(t('host.runner.account.kindSaved', { name: account }))
    }
    const added = created.value?.name === account ? created.value.billing : billing.value
    if (needsBudget(added, account, props.budgets)) {
      // The call replaces every budget, so it starts from what the server has now.
      const { data } = await budgetQuery.refetch(true)
      const { body } = budgetsWith(data ?? [], account, { daily: daily.value, monthly: monthly.value })
      await mutations.replaceBudgets.mutateAsync(body)
      done.value.push(t('host.runner.account.budgetSaved', { name: account }))
    }
    if (props.adding) {
      await attach(account, false)
    } else if (props.capacity.account === account) {
      notify.success(t('host.runner.account.saved'))
      reset()
    } else if (props.capacity.account) {
      // The account takes the place of the one the program has: ask first.
      replaceOpen.value = true
    } else {
      await attach(account, false)
    }
  } catch (error) {
    // A program with one login asks before its account is replaced. Otherwise the server says why.
    if (!isReplaceConflict(error) || props.adding || severalAccounts(agentType.value)) failed(error)
    else replaceOpen.value = true
  } finally {
    busy.value = false
  }
}

async function replaceConfirmed() {
  if (busy.value) return
  busy.value = true
  try {
    await attach(selected.value, true)
  } catch (error) {
    failed(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div v-if="!open" class="flex flex-wrap items-center gap-2 text-sm">
    <p class="min-w-0 wrap-anywhere">{{ t('host.runner.account.current', { name: current?.name ?? '' }) }}</p>
    <UiButton v-if="!fixed" type="button" variant="outline" size="sm" @click="changing = true">{{
      t('host.runner.account.change')
    }}</UiButton>
  </div>
  <form v-else novalidate class="flex max-w-[720px] min-w-0 flex-col gap-3" @submit.prevent="save">
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
    </UiAlert>
    <SelectField
      v-if="!fixed"
      v-model="selected"
      :label="t('host.runner.account.label', { program })"
      :options="choices"
      :error="errors.account"
    />
    <ProviderAccountFields
      v-if="isNew"
      v-model:values="values"
      :provider="agentType"
      with-name
      :errors="errors"
    />
    <SelectField
      v-if="askKind"
      v-model="kind"
      :label="t('providers.dialog.kind')"
      :hint="t('providers.dialog.kindHint')"
      :options="[
        { value: 'subscription', label: t('provider.billing.subscription') },
        { value: 'api', label: t('provider.billing.api') },
      ]"
    />
    <template v-if="askBudget">
      <p class="text-sm text-muted-foreground">{{ t('host.runner.account.budgetHint') }}</p>
      <TextField v-model="daily" :label="t('settings.budgets.daily')" :error="errors.daily" />
      <TextField v-model="monthly" :label="t('settings.budgets.monthly')" :error="errors.monthly" />
    </template>
    <div class="flex flex-wrap gap-2">
      <PendingButton type="submit" size="sm" :pending="busy">{{
        t('host.runner.account.save')
      }}</PendingButton>
      <UiButton
        v-if="settled || adding"
        type="button"
        variant="outline"
        size="sm"
        :disabled="busy"
        @click="reset"
        >{{ t('dialog.cancel') }}</UiButton
      >
    </div>
    <ConfirmDialog
      v-model:open="replaceOpen"
      :title="t('providers.account.replaceTitle', { runner: runner.name })"
      :description="t('providers.account.replaceText', { account: selected })"
      :confirm-label="t('providers.account.replace')"
      :cancel-label="t('dialog.cancel')"
      @confirm="replaceConfirmed"
    />
  </form>
</template>
