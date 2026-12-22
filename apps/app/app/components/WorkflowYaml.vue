<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy, Download } from '@lucide/vue'

// The saved workflow as the export writes it: read only, to copy or to download.
const props = defineProps<{ id: string; name: string }>()
const { t } = useI18n()
const notify = useNotify()
const query = useWorkflowExportQuery(
  () => props.id,
  () => true,
)
const yaml = computed(() => query.data.value ?? '')

async function copy() {
  try {
    await navigator.clipboard.writeText(yaml.value)
    notify.success(t('workflow.yaml.copied'))
  } catch {
    notify.error(t('workflow.yaml.copyFailed'))
  }
}

function download() {
  const link = document.createElement('a')
  const url = URL.createObjectURL(new Blob([yaml.value], { type: 'application/yaml' }))
  link.href = url
  link.download = `${
    props.name
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-|-$/g, '') || 'workflow'
  }.yaml`
  link.click()
  // The download has started. The address of the file is not needed any more.
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3" :aria-label="t('workflow.yaml.title')">
    <div v-if="query.status.value === 'pending'" role="status">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-40" />
    </div>
    <UiAlert v-else-if="query.status.value === 'error'" variant="destructive" role="alert">
      <UiAlertTitle>{{ t('states.error.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <UiButton variant="outline" size="sm" @click="query.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <template v-else>
      <div class="flex flex-wrap gap-2">
        <UiButton type="button" variant="outline" size="sm" @click="copy">
          <Copy />
          {{ t('workflow.yaml.copy') }}
        </UiButton>
        <UiButton type="button" variant="outline" size="sm" @click="download">
          <Download />
          {{ t('workflow.yaml.download') }}
        </UiButton>
      </div>
      <pre
        tabindex="0"
        class="min-w-0 overflow-x-auto rounded-md border bg-muted p-3 font-mono text-xs"
        data-testid="workflow-yaml"
        >{{ yaml }}</pre>
    </template>
  </section>
</template>
