<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// How a runner starts on its computer, in the details of its card.
const { t } = useI18n()
const { $settings } = useNuxtApp()
const command = computed(() => `runner run --server ${$settings.api_url} --token-file /path/to/token`)
</script>

<template>
  <DisclosureSection :title="t('runner.start.title')" level="h3" data-testid="runner-start">
    <div class="flex min-w-0 flex-col gap-3">
      <p class="text-muted-foreground">{{ t('runner.start.text') }}</p>
      <pre
        class="whitespace-pre-wrap wrap-anywhere rounded-md bg-muted p-3 font-mono text-sm"
      ><code>{{ command }}</code></pre>
      <p>
        <a
          :href="runnerGuideUrl($settings.docs_url)"
          target="_blank"
          rel="noopener noreferrer"
          class="text-primary underline underline-offset-4"
          >{{ t('runner.start.docs') }}</a
        >
      </p>
    </div>
  </DisclosureSection>
</template>
