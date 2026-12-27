<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Untrusted Markdown as safe elements. See utils/markdown.ts.
const props = defineProps<{ source: string }>()
const { t } = useI18n()
const tree = computed(() =>
  renderMarkdown(props.source, { code: t('markdown.code'), table: t('markdown.table') }),
)
</script>

<template>
  <component :is="tree" />
</template>
