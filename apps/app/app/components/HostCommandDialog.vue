<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CircleCheck, Copy, Loader } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The command that adds a machine as a host, and whether the machine is connected. Each opening makes a
// new command, which ends the one before.
const props = defineProps<{ host: Schemas['Host'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const format = useFormat()
const mutations = useAdminMutations()
const hosts = useAllHostsQuery()

// The host as it is now: the list is read again on every `host` event.
const current = computed(() => hosts.items.value.find((item) => item.id === props.host.id) ?? props.host)
const command = ref<Schemas['HostCommand'] | null>(null)
const failure = ref<string | null>(null)

async function create() {
  command.value = null
  failure.value = null
  try {
    command.value = await mutations.createHostCommand.mutateAsync(props.host.id)
  } catch (error) {
    failure.value = t(describeFailure(error).messageKey)
  }
}
watch(
  open,
  (isOpen) => {
    if (isOpen) void create()
  },
  { immediate: true },
)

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
  <UiDialog v-model:open="open">
    <UiDialogContent class="max-h-dvh overflow-y-auto sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle class="wrap-anywhere">{{
          t('host.command.title', { name: host.name })
        }}</UiDialogTitle>
        <UiDialogDescription>{{
          host.connection === 'ssh' ? t('host.command.moveDescription') : t('host.command.description')
        }}</UiDialogDescription>
      </UiDialogHeader>
      <UiAlert v-if="failure" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ failure }}</UiAlertDescription>
      </UiAlert>
      <template v-if="command">
        <pre
          class="rounded-md bg-muted p-3 font-mono text-sm break-all whitespace-pre-wrap"
          data-testid="host-command"
        ><code>{{ command.command }}</code></pre>
        <p class="text-sm text-muted-foreground">
          {{ t('host.command.expires', { time: format.dateTime(command.expires_at) }) }}
        </p>
        <div>
          <UiButton type="button" variant="outline" size="sm" @click="copy(command.command)">
            <Copy />
            {{ t('host.key.copyCommand') }}
          </UiButton>
        </div>
        <p class="flex items-center gap-2 text-sm" role="status" data-testid="host-command-state">
          <CircleCheck v-if="current.connected" class="size-4 shrink-0 text-primary" aria-hidden="true" />
          <Loader v-else class="size-4 shrink-0 animate-spin text-muted-foreground" aria-hidden="true" />
          {{ current.connected ? t('host.command.connected') : t('host.command.waiting') }}
        </p>
      </template>
      <UiDialogFooter>
        <UiButton type="button" @click="open = false">{{ t('host.key.done') }}</UiButton>
      </UiDialogFooter>
    </UiDialogContent>
  </UiDialog>
</template>
