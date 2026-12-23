<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('nav.hosts') })

const { query, items } = useHostListQuery()
// The server answers 409 while it has no master key for the keys of the hosts.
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
const forgetting = ref<Host | null>(null)
const forgetOpen = computed({
  get: () => forgetting.value !== null,
  set: (value: boolean) => {
    if (!value) forgetting.value = null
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

function byCommand(host: Host): boolean {
  return host.connection === 'command'
}

// A host that was added with its command takes an operation only while it is connected.
function unable(host: Host): boolean {
  return running(host) || (byCommand(host) && !host.connected)
}

function summary(host: Host): string {
  if (!byCommand(host)) {
    return t('host.summary', { user: host.login_user, address: host.address, port: host.port })
  }
  if (host.connected) return t('host.state.connected')
  if (!host.last_seen_at) return t('host.state.waiting')
  return t('host.state.lost', { time: format.dateTime(host.last_seen_at) })
}

// A host whose service is already connected has a move that failed: it starts again. Else the person
// runs the command on the machine first.
async function move(host: Host) {
  if (!host.connected) {
    commanding.value = host
    return
  }
  try {
    await mutations.startHostOperation.mutateAsync({ id: host.id, kind: 'move' })
  } catch (error) {
    notify.failure(error)
  }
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

// Set up is one button. A host without a pinned key is checked first: the setup opens after the
// person confirmed the key the check showed.
const setupAfterKey = ref<string | null>(null)
async function setUp(host: Host) {
  if (byCommand(host) || host.host_key_fingerprint) {
    settingUp.value = host
    return
  }
  setupAfterKey.value = host.id
  await check(host)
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

async function confirm(host: Host) {
  if (!host.pending_host_key_fingerprint) return
  try {
    const confirmed = await mutations.confirmHostKey.mutateAsync({
      id: host.id,
      fingerprint: host.pending_host_key_fingerprint,
    })
    notify.success(t('host.hostKey.confirmed'))
    if (setupAfterKey.value === host.id) {
      setupAfterKey.value = null
      settingUp.value = confirmed
    }
  } catch (error) {
    notify.failure(error)
  }
}

async function forget(host: Host) {
  try {
    await mutations.forgetHostKey.mutateAsync(host.id)
    notify.success(t('host.hostKey.forgotten'))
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
    :title="t('nav.hosts')"
    :status="frameStatus"
    :error="off ? null : query.error.value"
    :empty-title="t('hosts.empty.title')"
    :empty-text="t('hosts.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <UiButton :disabled="off" @click="creating = true">
        <Plus />
        {{ t('host.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('host.create.button') }}
      </UiButton>
    </template>

    <UiAlert v-if="off" role="note" data-testid="hosts-off">
      <UiAlertTitle>{{ t('hosts.off.title') }}</UiAlertTitle>
      <UiAlertDescription>{{ t('hosts.off.text') }}</UiAlertDescription>
    </UiAlert>

    <ul class="flex flex-col gap-3">
      <li v-for="host in items" :key="host.id" :data-testid="`host-${host.name}`">
        <UiCard>
          <UiCardHeader>
            <h2 class="leading-none font-semibold wrap-anywhere">{{ host.name }}</h2>
            <UiCardDescription class="wrap-anywhere" data-testid="host-summary">
              {{ summary(host) }}
            </UiCardDescription>
          </UiCardHeader>
          <UiCardContent class="flex flex-col gap-4">
            <UiAlert v-if="!byCommand(host) && host.pending_host_key_fingerprint" role="note">
              <UiAlertTitle>{{ t('host.hostKey.pendingTitle') }}</UiAlertTitle>
              <UiAlertDescription>
                <p>{{ t('host.hostKey.pendingText') }}</p>
                <p class="mt-2 font-mono break-all" data-testid="host-fingerprint">
                  {{ host.pending_host_key_fingerprint }}
                </p>
                <UiButton size="sm" class="mt-3" @click="confirm(host)">{{
                  t('host.hostKey.confirm')
                }}</UiButton>
              </UiAlertDescription>
            </UiAlert>
            <p
              v-else-if="!byCommand(host) && host.host_key_fingerprint"
              class="text-sm text-muted-foreground"
            >
              {{ t('host.hostKey.pinned') }}
              <span class="font-mono break-all">{{ host.host_key_fingerprint }}</span>
            </p>
            <p v-else-if="!byCommand(host)" class="text-sm text-muted-foreground">
              {{ t('host.hostKey.none') }}
            </p>
            <UiAlert v-if="host.login_state === 'outdated'" role="note" data-testid="host-login-outdated">
              <UiAlertTitle>{{ t('host.login.outdatedTitle') }}</UiAlertTitle>
              <UiAlertDescription>
                <p>{{ t('host.login.outdatedText') }}</p>
                <UiButton size="sm" class="mt-3" :disabled="unable(host)" @click="sendLogin(host)">{{
                  t('host.login.send')
                }}</UiButton>
              </UiAlertDescription>
            </UiAlert>
            <HostOperation
              v-if="host.last_operation"
              :operation="host.last_operation"
              :connection="host.connection"
            />
            <p v-else class="text-sm text-muted-foreground">{{ t('host.operation.none') }}</p>
            <HostRunner v-if="settledRunner(host)" :runner-id="settledRunner(host)!" />
          </UiCardContent>
          <UiCardFooter class="flex flex-wrap gap-2">
            <UiButton size="sm" :disabled="unable(host)" @click="setUp(host)">{{
              t('host.setup.button')
            }}</UiButton>
            <UiButton size="sm" variant="secondary" :disabled="unable(host)" @click="check(host)">{{
              t('host.check.button')
            }}</UiButton>
            <UiButton
              v-if="managed(host)"
              size="sm"
              variant="secondary"
              :disabled="unable(host)"
              @click="update(host)"
              >{{ t('host.update.button') }}</UiButton
            >
            <UiButton
              v-if="managed(host)"
              size="sm"
              variant="outline"
              :disabled="unable(host)"
              @click="removingRunner = host"
              >{{ t('host.removeRunner.button') }}</UiButton
            >
            <UiButton variant="outline" size="sm" @click="editing = host">{{
              byCommand(host) ? t('host.edit.rename') : t('host.edit.button')
            }}</UiButton>
            <UiButton v-if="byCommand(host)" variant="outline" size="sm" @click="commanding = host">{{
              t('host.command.new')
            }}</UiButton>
            <UiButton v-else variant="outline" size="sm" :disabled="running(host)" @click="move(host)">{{
              t('host.command.move')
            }}</UiButton>
            <UiButton
              v-if="host.host_key_fingerprint || host.pending_host_key_fingerprint"
              variant="outline"
              size="sm"
              @click="forgetting = host"
            >
              {{ t('host.hostKey.forget') }}
            </UiButton>
            <UiButton variant="outline" size="sm" @click="removing = host">{{
              t('host.remove.button')
            }}</UiButton>
          </UiCardFooter>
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
        v-model:open="forgetOpen"
        :title="t('host.hostKey.forgetTitle', { name: forgetting?.name ?? '' })"
        :description="t('host.hostKey.forgetText')"
        :confirm-label="t('host.hostKey.forget')"
        :cancel-label="t('dialog.cancel')"
        @confirm="forgetting && forget(forgetting)"
      />
      <ConfirmDialog
        v-model:open="removeRunnerOpen"
        :title="t('host.removeRunner.title', { name: removingRunner?.name ?? '' })"
        :description="
          t('host.removeRunner.text', { address: removingRunner?.address ?? removingRunner?.name ?? '' })
        "
        :confirm-label="t('host.removeRunner.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="removingRunner && removeRunner(removingRunner)"
      />
      <ConfirmDialog
        v-model:open="removeOpen"
        :title="t('host.remove.title', { name: removing?.name ?? '' })"
        :description="
          removing && byCommand(removing)
            ? t('host.remove.commandText', { command: uninstallHostCommand })
            : t('host.remove.text')
        "
        :confirm-label="t('host.remove.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="removing && remove(removing)"
      />
    </template>
  </ViewFrame>
</template>
