<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The providers: one card per agent program with its accounts, their limits and the runners they are on.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('nav.providers') })

const accounts = useProviderAccountsQuery()
const { items: runners } = useRunnerListQuery()
const settings = useSettingsQuery()

const status = computed<ViewStatus>(() => {
  if (accounts.status.value === 'pending') return 'loading'
  if (accounts.status.value === 'error' && !accounts.data.value) return 'error'
  return 'content'
})
const cards = computed(() => accountsByProvider(accounts.data.value?.items ?? []))
const names = computed(() => (accounts.data.value?.items ?? []).map((account) => account.name))

type Account = Schemas['ProviderAccount']
type AgentType = Schemas['AgentType']

const adding = ref<AgentType | null>(null)
const editing = ref<Account | null>(null)
const removing = ref<Account | null>(null)
const signingIn = ref<{ runner: Schemas['Runner']; agentType: AgentType; account: string } | null>(null)
const dialogOpen = computed({
  get: () => adding.value !== null || editing.value !== null,
  set: (value: boolean) => {
    if (!value) adding.value = editing.value = null
  },
})
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (value: boolean) => {
    if (!value) removing.value = null
  },
})
const signInOpen = computed({
  get: () => signingIn.value !== null,
  set: (value: boolean) => {
    if (!value) signingIn.value = null
  },
})

// The dialogs that a button of a card or the menu of an account starts.
const remember = useOpener(() => dialogOpen.value || removeOpen.value || signInOpen.value)
/** The button that has the focus, for a start that does not say which button it was. */
const focused = () => remember(document.activeElement as HTMLElement)
function askAdd(provider: AgentType) {
  focused()
  adding.value = provider
}
function askEdit(account: Account, button: HTMLElement) {
  remember(button)
  editing.value = account
}
function askRemove(account: Account, button: HTMLElement) {
  remember(button)
  removing.value = account
}
function askSignIn(runner: Schemas['Runner'], agentType: AgentType, account: string) {
  focused()
  signingIn.value = { runner, agentType, account }
}

async function remove(account: Account) {
  try {
    await mutations.deleteProviderAccount.mutateAsync(account.name)
    notify.success(t('providers.account.removed', { name: account.name }))
  } catch (error) {
    notify.failure(error)
  }
}

const independentBusy = ref(false)
async function setIndependent(value: boolean) {
  if (!settings.data.value) return
  independentBusy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({ independent_family: value })
    notify.success(t('providers.independent.done'))
  } catch (error) {
    notify.failure(error)
  } finally {
    independentBusy.value = false
  }
}
</script>

<template>
  <ViewFrame
    :title="t('nav.providers')"
    :status="status"
    shape="cards"
    :error="accounts.error.value"
    :empty-title="t('providers.empty.title')"
    :empty-text="t('providers.empty.text')"
    @retry="accounts.refetch()"
  >
    <template #skeleton>
      <LoadingSkeleton shape="cards" grid="grid-cols-1 xl:grid-cols-2 2xl:grid-cols-3" :count="6" />
    </template>
    <template #intro>
      <p>{{ t('providers.intro') }}</p>
    </template>
    <UiField orientation="horizontal">
      <UiSwitch
        id="provider-independent-family"
        :model-value="settings.data.value?.independent_family ?? false"
        :disabled="!settings.data.value || independentBusy"
        @update:model-value="setIndependent($event === true)"
      />
      <UiFieldContent>
        <UiFieldLabel for="provider-independent-family">{{ t('providers.independent.label') }}</UiFieldLabel>
        <UiFieldDescription>{{ t('providers.independent.hint') }}</UiFieldDescription>
      </UiFieldContent>
    </UiField>

    <DefaultRunCard />

    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2 2xl:grid-cols-3">
      <ProviderCard
        v-for="card in cards"
        :key="card.provider"
        :provider="card.provider"
        :accounts="card.accounts"
        :runners="runners"
        @add="askAdd(card.provider)"
        @edit="askEdit"
        @remove="askRemove"
        @sign-in="askSignIn"
      />
      <UiCard data-testid="provider-api-keys">
        <UiCardHeader data-layout-column>
          <h2 class="leading-none font-semibold">{{ t('providers.apiKeys.title') }}</h2>
          <UiCardDescription>{{ t('providers.apiKeys.soon') }}</UiCardDescription>
        </UiCardHeader>
      </UiCard>
    </div>

    <template #dialogs>
      <ProviderAccountDialog
        v-if="adding || editing"
        :key="editing?.name ?? adding ?? ''"
        v-model:open="dialogOpen"
        :provider="(editing?.provider ?? adding) as AgentType"
        :account="editing ?? undefined"
        :runners="runners"
        :names="names"
      />
      <ConfirmDialog
        v-model:open="removeOpen"
        :title="t('providers.account.removeTitle', { name: removing?.name ?? '' })"
        :description="
          t(
            'providers.account.removeText',
            { count: removing?.runners.length ?? 0 },
            removing?.runners.length ?? 0,
          )
        "
        :confirm-label="t('providers.account.remove')"
        :cancel-label="t('dialog.cancel')"
        @confirm="removing && remove(removing)"
      />
      <SignInDialog
        v-if="signingIn"
        :key="`${signingIn.runner.id}-${signingIn.agentType}-${signingIn.account}`"
        v-model:open="signInOpen"
        :runner="signingIn.runner"
        :agent-type="signingIn.agentType"
        :account="signingIn.account"
      />
    </template>
  </ViewFrame>
</template>
