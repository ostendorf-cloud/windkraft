<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ runner: Schemas['Runner'] | undefined; agent: Schemas['AgentType'] }>()
const { t } = useI18n()
const { items } = useAllHostsQuery()
const mutations = useAdminMutations()
const host = computed(() => items.value.find((h) => h.runner_id === props.runner?.id && h.setup_succeeded))
const chartValue = computed(() => `${props.agent}Enabled: true`)
const program = computed(() => t(`signIn.agent.${props.agent}`))
const pending = useState<Record<string, boolean>>('adding-program', () => ({}))
const busy = computed(
  () => host.value && (pending.value[host.value.id] || host.value.last_operation?.state === 'running'),
)
const failed = ref(false)

async function install() {
  const h = host.value
  if (!h?.connected || busy.value || props.agent === 'opencode') return
  pending.value[h.id] = true
  failed.value = false
  try {
    await mutations.startHostSetup(h.id, { add_agent: props.agent })
  } catch {
    failed.value = true
  } finally {
    pending.value[h.id] = false
  }
}
</script>

<template>
  <div class="flex min-w-0 basis-full flex-col items-start gap-2 wrap-anywhere">
    <p>{{ t('signIn.missing', { agent: program }) }}</p>
    <p v-if="agent === 'opencode'">{{ t('signIn.manual') }}</p>
    <p v-else-if="runner?.platform === 'kubernetes'">
      {{ t('signIn.chart', { value: chartValue }) }}
    </p>
    <template v-else-if="host">
      <p v-if="busy" role="status">{{ t('signIn.installing') }}</p>
      <p v-else-if="!host.connected">{{ t('signIn.reconnect') }}</p>
      <template v-else>
        <p
          v-if="failed || (host.last_operation?.kind === 'setup' && host.last_operation.state === 'failed')"
          role="alert"
        >
          {{ t('signIn.installFailed') }}
        </p>
        <p>{{ t('signIn.restart') }}</p>
        <UiButton type="button" variant="outline" size="sm" @click="install">{{
          t('signIn.install', { agent: program })
        }}</UiButton>
      </template>
    </template>
    <p v-else>{{ t('signIn.manual') }}</p>
  </div>
</template>
