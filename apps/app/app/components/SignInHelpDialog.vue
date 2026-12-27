<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// Claude Code and Antigravity ask for a code that the person pastes back into the program. That code would
// have to pass through windkraft, so these programs sign in on the host: this dialog shows the command.
const props = defineProps<{
  runner: Schemas['Runner']
  agentType: Schemas['AgentType']
  account?: string | null
  /** The command of the server for this account. Without one, the one of the default login. */
  command?: string | null
}>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ check: [] }>()

const { t } = useI18n()
const notify = useNotify()
const shown = computed(() => props.command ?? hostCommand(props.agentType) ?? '')
const agentName = computed(() => t(`signIn.agent.${props.agentType}`))
// The account is named when the runner has several of the program.
const title = computed(() => {
  const params = { agent: agentName.value, runner: props.runner.name, account: props.account }
  const several = props.runner.capacity.filter((item) => item.agent_type === props.agentType).length > 1
  return several && props.account ? t('signIn.help.titleAccount', params) : t('signIn.help.title', params)
})

async function copy() {
  try {
    await navigator.clipboard.writeText(shown.value)
    notify.success(t('signIn.copied'))
  } catch {
    notify.error(t('signIn.copyFailed'))
  }
}

function check() {
  emit('check')
  open.value = false
}
</script>

<template>
  <UiDialog v-model:open="open">
    <UiDialogContent class="sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle class="wrap-anywhere">{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ t('signIn.help.description') }}</UiDialogDescription>
      </UiDialogHeader>
      <div class="flex gap-2">
        <pre
          class="min-w-0 flex-1 whitespace-pre-wrap wrap-anywhere rounded-md bg-muted p-3 font-mono text-sm"
        ><code data-testid="sign-in-command">{{ shown }}</code></pre>
        <UiButton type="button" variant="outline" @click="copy">
          <Copy />
          {{ t('signIn.copy') }}
        </UiButton>
      </div>
      <p class="text-sm text-muted-foreground">{{ t('signIn.help.why', { agent: agentName }) }}</p>
      <UiDialogFooter>
        <UiButton type="button" variant="outline" @click="open = false">{{ t('signIn.close') }}</UiButton>
        <UiButton type="button" @click="check">{{ t('signIn.check') }}</UiButton>
      </UiDialogFooter>
    </UiDialogContent>
  </UiDialog>
</template>
