<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// How the assignment of a published release compares with the Git tags. It only shows: nothing of a
// task changes because of a tag.
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{
  check: Schemas['ReleaseTagCheck']
  version: string
  selected: string | null
  busy?: boolean
}>()
const emit = defineEmits<{ check: [] }>()

const { t } = useI18n()
const format = useFormat()
const route = useRoute()
const { $settings } = useNuxtApp()

const view = computed(() => tagCheckView(props.check))
const to = (task: string) => ({ query: { ...route.query, task, proposal: undefined } })
const lists = computed(() => [
  {
    key: 'differences',
    title: t('releases.tagCheck.differ'),
    count: props.check.counts.different,
    rows: props.check.differences.map((d) => ({
      id: d.task_id,
      number: d.number,
      title: d.title,
      text: t(`releases.tagCheck.difference.${tagDifference(d)}`, {
        released: d.released_in ?? '',
        tag: d.tag_version ?? '',
      }),
    })),
  },
  {
    key: 'notChecked',
    title: t('releases.tagCheck.notChecked'),
    count: props.check.counts.not_checked,
    rows: props.check.not_checked.map((s) => ({
      id: s.task_id,
      number: s.number,
      title: s.title,
      text: t(`releases.tagCheck.skipped.${s.reason}`),
    })),
  },
])
</script>

<template>
  <section class="flex flex-col gap-2 text-sm" :aria-label="t('releases.tagCheck.label')">
    <p v-if="view === 'noApp' || view === 'open'" class="text-muted-foreground">{{ t('releases.note') }}</p>
    <p v-else-if="view === 'pending'" role="status" class="text-muted-foreground">
      {{ t('releases.tagCheck.pending') }}
    </p>
    <p v-else-if="view === 'failed'" role="status" class="wrap-anywhere">
      {{ t(`releases.tagCheck.failed.${check.reason ?? 'unreadable'}`, { version }) }}
    </p>
    <template v-else>
      <p role="status">
        {{
          t('releases.tagCheck.summary', {
            matching: check.counts.matching,
            different: check.counts.different,
            skipped: check.counts.not_checked,
            time: format.dateTime(check.checked_at),
          })
        }}
      </p>
      <p class="text-muted-foreground">{{ t('releases.tagCheck.limit') }}</p>
      <template v-for="list in lists" :key="list.key">
        <div v-if="list.count > 0" class="flex flex-col gap-2">
          <h2 class="font-medium">{{ list.title }} ({{ list.count }})</h2>
          <ul class="flex flex-col gap-2" :aria-label="list.title">
            <li v-for="row in list.rows" :key="row.id">
              <ListRow
                :to="to(row.id)"
                :selected="selected === row.id"
                :number="row.number"
                :title="row.title"
                :line="[row.text]"
              />
            </li>
          </ul>
          <p v-if="list.count > list.rows.length" class="text-muted-foreground">
            {{ t('releases.shown', { shown: list.rows.length, count: list.count }) }}
          </p>
        </div>
      </template>
    </template>
    <div class="flex flex-wrap items-center gap-3">
      <PendingButton
        v-if="view === 'open' || view === 'done' || view === 'failed'"
        variant="outline"
        size="sm"
        :pending="busy"
        @click="emit('check')"
      >
        {{ view === 'open' ? t('releases.tagCheck.start') : t('releases.tagCheck.again') }}
      </PendingButton>
      <a
        v-if="view === 'noApp' || view === 'failed'"
        :href="tagCheckGuideUrl($settings.docs_url)"
        target="_blank"
        rel="noopener noreferrer"
        class="inline-flex min-h-6 items-center text-primary underline underline-offset-4"
        >{{ t('releases.tagCheck.guide') }}</a
      >
    </div>
  </section>
</template>
