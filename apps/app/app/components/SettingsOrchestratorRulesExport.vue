<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy, Download } from '@lucide/vue'
import { formatRules } from '~/utils/rules-text'

// The enabled rules as text: read only, to copy or to download.
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const rules = useOrchestratorRulesQuery()
const projects = useProjectListQuery(true)

const loaded = computed(
  () => !!rules.data.value && projects.query.status.value === 'success' && !projects.query.hasNextPage.value,
)
const status = computed(() => {
  if (loaded.value) return 'content'
  return rules.status.value === 'error' || projects.query.status.value === 'error' ? 'error' : 'loading'
})
const text = computed(() =>
  loaded.value ? formatRules(rules.data.value?.items ?? [], projects.items.value) : '',
)

function retry() {
  void rules.refetch()
  void projects.query.refetch()
}

async function copy() {
  try {
    await navigator.clipboard.writeText(text.value)
    notify.success(t('orchestrator.settings.rules.export.copied'))
  } catch {
    notify.error(t('orchestrator.settings.rules.export.copyFailed'))
  }
}

function download() {
  const link = document.createElement('a')
  const url = URL.createObjectURL(new Blob([text.value], { type: 'text/plain;charset=utf-8' }))
  link.href = url
  link.download = 'orchestrator-rules.txt'
  link.click()
  // The download has started. The address of the file is not needed any more.
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
</script>

<template>
  <UiDialog v-model:open="open">
    <CustomDialogContent :close-label="t('dialog.close')" class="max-h-dvh overflow-y-auto sm:max-w-3xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ t('orchestrator.settings.rules.export.title') }}</UiDialogTitle>
        <UiDialogDescription>{{ t('orchestrator.settings.rules.export.description') }}</UiDialogDescription>
      </UiDialogHeader>
      <div class="flex min-w-0 flex-col gap-3">
        <ViewState
          :status="status"
          :error="status === 'error' ? (rules.error.value ?? projects.query.error.value) : undefined"
          :count="1"
          @retry="retry"
        >
          <div class="flex flex-wrap gap-2">
            <UiButton type="button" variant="outline" size="sm" @click="copy">
              <Copy />
              {{ t('orchestrator.settings.rules.export.copy') }}
            </UiButton>
            <UiButton type="button" variant="outline" size="sm" @click="download">
              <Download />
              {{ t('orchestrator.settings.rules.export.download') }}
            </UiButton>
          </div>
          <pre
            tabindex="0"
            class="max-h-96 min-w-0 overflow-auto rounded-md border bg-muted p-3 font-mono text-xs whitespace-pre-wrap wrap-anywhere"
            :aria-label="t('orchestrator.settings.rules.export.text')"
            role="region"
            data-testid="rules-export"
            >{{ text }}</pre>
        </ViewState>
      </div>
    </CustomDialogContent>
  </UiDialog>
</template>
