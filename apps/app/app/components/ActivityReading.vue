<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The findings of the reading as sentences. A key this app does not know is left out.
const props = defineProps<{ findings: Finding[] }>()

const { t, te, locale } = useI18n()
const format = useFormat()

const sentences = computed(() =>
  props.findings
    .filter((f) => te(`activity.reading.${f.key}`))
    .map((f) => ({
      key: `${f.key}${f.runner_id ?? ''}`,
      text: t(
        `activity.reading.${f.key}`,
        findingValues(f, {
          duration: (s) => spanText(locale.value, s),
          percent: format.percent,
          unknown: t('activity.unknown'),
          reason: (r) => (te(`activity.runnerReason.${r}`) ? t(`activity.runnerReason.${r}`) : r),
          quota: (values) => t('activity.reading.quota', values),
        }),
      ).trim(),
    })),
)
</script>

<template>
  <ul class="flex list-disc flex-col gap-2 pl-5" data-testid="activity-reading-findings">
    <li v-for="s in sentences" :key="s.key" class="wrap-anywhere">{{ s.text }}</li>
  </ul>
</template>
