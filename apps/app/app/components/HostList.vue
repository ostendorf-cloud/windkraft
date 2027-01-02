<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

// The machines that windkraft sets up a runner on: the second view of Runners.

const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()

const { query, items } = useHostListQuery()
// The server answers 409 while it has no master key for the stored logins of hosts.
const off = computed(() => query.error.value instanceof ApiError && query.error.value.code === 'conflict')
const status = useViewState(query, () => items.value.length)
const frameStatus = computed(() => (off.value ? 'content' : status.value))

type Host = Schemas['Host']

const creating = ref(false)
const editing = ref<Host | null>(null)
const editOpen = computed({
  get: () => editing.value !== null,
  set: (value: boolean) => {
    if (!value) editing.value = null
  },
})
const settingUp = ref<Host | null>(null)
const setupOpen = computed({
  get: () => settingUp.value !== null,
  set: (value: boolean) => {
    if (!value) settingUp.value = null
  },
})
const removing = ref<Host | null>(null)
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (value: boolean) => {
    if (!value) removing.value = null
  },
})

const removingRunner = ref<Host | null>(null)
const removeRunnerOpen = computed({
  get: () => removingRunner.value !== null,
  set: (value: boolean) => {
    if (!value) removingRunner.value = null
  },
})

const commanding = ref<Host | null>(null)
const commandOpen = computed({
  get: () => commanding.value !== null,
  set: (value: boolean) => {
    if (!value) commanding.value = null
  },
})

// The dialogs that a button or the menu of a card starts. The setup of a new host can follow its creation.
const remember = useOpener(
  () =>
    creating.value ||
    editOpen.value ||
    setupOpen.value ||
    removeOpen.value ||
    removeRunnerOpen.value ||
    commandOpen.value,
)
/** The button that has the focus, for a start that does not say which button it was. */
const focused = () => remember(document.activeElement as HTMLElement)
function create() {
  focused()
  creating.value = true
}
function askSetup(host: Host) {
  focused()
  settingUp.value = host
}
type HostDialogKind = 'removingRunner' | 'editing' | 'commanding' | 'removing'
function ask(kind: HostDialogKind, host: Host, button: HTMLElement) {
  remember(button)
  ;({ removingRunner, editing, commanding, removing })[kind].value = host
}

// A host takes an operation only while its machine is connected.
function unable(host: Host): boolean {
  return running(host) || !host.connected
}

function summary(host: Host): string {
  if (host.connected) return t('host.state.connected')
  if (!host.last_seen_at) return t('host.state.waiting')
  return t('host.state.lost', { time: format.dateTime(host.last_seen_at) })
}

// The runner of a host, once no setup, update or removal runs on it.
function settledRunner(host: Host): string | null {
  const last = host.last_operation
  const changing = last?.state === 'running' && last.kind !== 'check'
  return changing ? null : (host.runner_id ?? null)
}

// Update and Remove runner need a host that a setup from here made: the server refuses any other.
function managed(host: Host): boolean {
  const last = host.last_operation
  return host.runner_id != null || (last?.kind === 'setup' && last.state === 'succeeded')
}

function running(host: Host): boolean {
  return host.last_operation?.state === 'running'
}

async function check(host: Host) {
  try {
    await mutations.startHostOperation.mutateAsync({ id: host.id, kind: 'check' })
  } catch (error) {
    notify.failure(error)
  }
}

async function update(host: Host) {
  try {
    await mutations.startHostOperation.mutateAsync({ id: host.id, kind: 'update' })
  } catch (error) {
    notify.failure(error)
  }
}

async function sendLogin(host: Host) {
  try {
    await mutations.startHostOperation.mutateAsync({ id: host.id, kind: 'logins' })
  } catch (error) {
    notify.failure(error)
  }
}

async function removeRunner(host: Host) {
  try {
    await mutations.startHostOperation.mutateAsync({ id: host.id, kind: 'remove' })
  } catch (error) {
    notify.failure(error)
  }
}

async function remove(host: Host) {
  try {
    await mutations.deleteHost.mutateAsync(host.id)
    notify.success(t('host.remove.done'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <ViewFrame
    :title="t('nav.runners')"
    :status="frameStatus"
    shape="cards"
    :error="off ? null : query.error.value"
    :empty-title="t('hosts.empty.title')"
    :empty-text="t('hosts.empty.text')"
    @retry="query.refetch()"
  >
    <template #skeleton>
      <LoadingSkeleton shape="cards" grid="grid-cols-1" :count="3" />
    </template>
    <template #intro><slot name="tabs" /></template>
    <template #action>
      <UiButton :disabled="off" @click="create">
        <Plus />
        {{ t('host.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="create">
        <Plus />
        {{ t('host.create.button') }}
      </UiButton>
    </template>

    <UiAlert v-if="off" role="note" data-testid="hosts-off">
      <UiAlertTitle>{{ t('hosts.off.title') }}</UiAlertTitle>
      <UiAlertDescription>{{ t('hosts.off.text') }}</UiAlertDescription>
    </UiAlert>

    <ul class="flex flex-col gap-3">
      <li
        v-for="host in items"
        :key="host.id"
        :data-layout-rows="settledRunner(host) ? 'runner-configuration' : undefined"
        :data-testid="`host-${host.name}`"
      >
        <UiCard>
          <UiCardHeader>
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
              <!-- The logo stays beside the first line of the name. -->
              <div class="flex min-w-0 items-start gap-2">
                <PlatformLogo v-if="host.platform" :platform="host.platform" class="-mt-0.5" />
                <h2 class="min-w-0 leading-none font-semibold wrap-anywhere">{{ host.name }}</h2>
              </div>
              <div class="ml-auto flex items-center gap-2">
                <UiButton size="sm" :disabled="unable(host)" @click="askSetup(host)">{{
                  t('host.setup.button')
                }}</UiButton>
                <RowMenu v-slot="{ choose }" :name="host.name">
                  <UiDropdownMenuItem :disabled="unable(host)" @select="check(host)">{{
                    t('host.check.button')
                  }}</UiDropdownMenuItem>
                  <template v-if="managed(host)">
                    <UiDropdownMenuItem :disabled="unable(host)" @select="update(host)">{{
                      t('host.update.button')
                    }}</UiDropdownMenuItem>
                    <UiDropdownMenuItem
                      variant="destructive"
                      :disabled="unable(host)"
                      @select="choose((button) => ask('removingRunner', host, button))"
                      >{{ t('host.removeRunner.button') }}</UiDropdownMenuItem
                    >
                  </template>
                  <UiDropdownMenuItem @select="choose((button) => ask('editing', host, button))">{{
                    t('host.edit.button')
                  }}</UiDropdownMenuItem>
                  <UiDropdownMenuItem @select="choose((button) => ask('commanding', host, button))">{{
                    t('host.command.new')
                  }}</UiDropdownMenuItem>
                  <UiDropdownMenuItem
                    variant="destructive"
                    @select="choose((button) => ask('removing', host, button))"
                    >{{ t('host.remove.button') }}</UiDropdownMenuItem
                  >
                </RowMenu>
              </div>
            </div>
            <UiCardDescription class="wrap-anywhere" data-testid="host-summary">
              {{ summary(host) }}
            </UiCardDescription>
          </UiCardHeader>
          <UiCardContent class="flex flex-col gap-4">
            <UiAlert v-if="host.login_state === 'outdated'" role="note" data-testid="host-login-outdated">
              <UiAlertTitle>{{ t('host.login.outdatedTitle') }}</UiAlertTitle>
              <UiAlertDescription>
                <p>{{ t('host.login.outdatedText') }}</p>
                <UiButton size="sm" class="mt-3" :disabled="unable(host)" @click="sendLogin(host)">{{
                  t('host.login.send')
                }}</UiButton>
              </UiAlertDescription>
            </UiAlert>
            <HostOperation v-if="host.last_operation" :operation="host.last_operation" />
            <p v-else class="text-sm text-muted-foreground">{{ t('host.operation.none') }}</p>
            <HostRunner v-if="settledRunner(host)" :runner-id="settledRunner(host)!" />
          </UiCardContent>
        </UiCard>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />

    <template #dialogs>
      <HostDialog v-model:open="creating" />
      <HostSetupDialog v-if="settingUp" :key="settingUp.id" v-model:open="setupOpen" :host="settingUp" />
      <HostDialog v-if="editing" :key="editing.id" v-model:open="editOpen" :host="editing" />
      <HostCommandDialog
        v-if="commanding"
        :key="commanding.id"
        v-model:open="commandOpen"
        :host="commanding"
      />
      <ConfirmDialog
        v-model:open="removeRunnerOpen"
        :title="t('host.removeRunner.title', { name: removingRunner?.name ?? '' })"
        :description="t('host.removeRunner.text', { name: removingRunner?.name ?? '' })"
        :confirm-label="t('host.removeRunner.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="removingRunner && removeRunner(removingRunner)"
      />
      <ConfirmDialog
        v-model:open="removeOpen"
        :title="t('host.remove.title', { name: removing?.name ?? '' })"
        :description="t('host.remove.text', { command: uninstallHostCommand })"
        :confirm-label="t('host.remove.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="removing && remove(removing)"
      />
    </template>
  </ViewFrame>
</template>
