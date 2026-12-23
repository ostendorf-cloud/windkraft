<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The public key of a host and the command that adds it to `authorized_keys`.
const props = defineProps<{ host: Schemas['Host'] }>()
defineEmits<{ copy: [text: string] }>()
const { t } = useI18n()
const command = computed(() => authorizedKeysCommand(props.host.public_key ?? ''))
</script>

<template>
  <div class="flex flex-col gap-3">
    <UiField>
      <UiFieldLabel :for="`host-public-key-${host.id}`">{{ t('host.key.public') }}</UiFieldLabel>
      <UiInput
        :id="`host-public-key-${host.id}`"
        :model-value="host.public_key ?? ''"
        readonly
        class="font-mono"
        @focus="($event.target as HTMLInputElement).select()"
      />
      <UiFieldDescription>{{ t('host.key.publicHint') }}</UiFieldDescription>
    </UiField>
    <UiField>
      <UiFieldLabel>{{ t('host.key.command', { user: host.login_user }) }}</UiFieldLabel>
      <pre class="overflow-x-auto rounded-md bg-muted p-3 font-mono text-sm"><code>{{ command }}</code></pre>
    </UiField>
    <div class="flex gap-2">
      <UiButton type="button" variant="outline" size="sm" @click="$emit('copy', host.public_key ?? '')">
        <Copy />
        {{ t('host.key.copyKey') }}
      </UiButton>
      <UiButton type="button" variant="outline" size="sm" @click="$emit('copy', command)">
        <Copy />
        {{ t('host.key.copyCommand') }}
      </UiButton>
    </div>
  </div>
</template>
