<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ summary: Schemas['UsageSummary'] }>()
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
const utcDate = (value: string) => format.date(value, 'UTC')
const number = (n: number | null) => (n === null ? t('attribution.unknown') : format.number(Math.round(n)))
const costs = computed(() => [
  { label: t('attribution.task'), cost: props.summary.tasks },
  { label: t('attribution.merge'), cost: props.summary.merges },
])
</script>

<template>
  <section class="min-w-0 space-y-3 break-words [overflow-wrap:anywhere]" data-testid="usage-attribution">
    <h2 class="text-lg font-semibold">{{ t('attribution.title') }}</h2>
    <p class="text-sm text-muted-foreground">{{ t('attribution.scope') }}</p>
    <dl class="grid gap-4 sm:grid-cols-2">
      <div v-for="{ label, cost } in costs" :key="label" class="min-w-0">
        <dt>{{ label }}</dt>
        <dd class="text-2xl font-semibold tabular-nums">{{ number(cost.current.average) }}</dd>
        <dd class="text-sm">
          {{
            t('attribution.coverage', {
              n: number(cost.current.measured),
              total: number(cost.current.eligible),
            })
          }}
        </dd>
        <dd v-if="cost.current.measured" class="text-sm">
          {{
            t('attribution.parts', {
              input: number(cost.current.input),
              read: number(cost.current.cache_read),
              write: number(cost.current.cache_write),
              output: number(cost.current.output),
            })
          }}
        </dd>
        <dd v-if="cost.change_percent !== null" class="text-sm">
          {{
            t('attribution.change', {
              change: number(cost.change_percent),
              previous: number(cost.previous.average),
            })
          }}
        </dd>
      </div>
    </dl>
    <p v-if="summary.unidentified">{{ t('attribution.unresolved', { n: number(summary.unidentified) }) }}</p>
    <div
      v-for="notice in summary.notices"
      :key="JSON.stringify(notice)"
      class="rounded-md border p-3 text-sm"
    >
      <strong
        >{{ t(`attribution.codes.${notice.cause}`) }} · {{ notice.provider }} {{ notice.step }}
        {{ notice.name }}</strong
      >
      <p>{{ notice.workflow }}</p>
      <p>
        {{ utcDate(notice.from) }} – {{ utcDate(notice.to) }} {{ t('attribution.utc') }} ·
        {{
          t('attribution.samples', {
            value: notice.cause === 'missing' ? number(notice.affected) : number(notice.current),
            n: number(notice.samples),
          })
        }}
      </p>
      <p v-if="notice.previous !== null">
        {{ utcDate(notice.previous_from) }} – {{ utcDate(notice.from) }} {{ t('attribution.utc') }} ·
        {{
          t('attribution.samples', {
            value:
              notice.cause === 'missing'
                ? number(notice.previous * notice.previous_samples)
                : number(notice.previous),
            n: number(notice.previous_samples),
          })
        }}
      </p>
    </div>
    <details class="text-sm">
      <summary class="cursor-pointer font-medium">
        {{ t('attribution.reading', { runs: number(summary.runs) }) }}
      </summary>
      <ViewState
        v-if="!summary.reading.length"
        status="empty"
        :empty-title="t('attribution.empty')"
        :empty-text="t('attribution.expand')"
      />
      <p v-for="g in summary.reading" :key="g.group" class="mt-2">
        <strong>{{ t(`attribution.codes.${g.group}`) }}</strong>
        {{
          t('attribution.bytes', {
            n: number(g.commands && !g.measured ? null : g.bytes),
            runs: number(g.runs),
            max: number(g.commands && !g.measured ? null : g.largest),
            partial: number(g.partial),
          })
        }}
        <template v-if="g.commands">{{
          t('attribution.commandCounts', {
            n: number(g.measured),
            count: number(g.commands),
            average: format.number(g.commands / g.runs),
          })
        }}</template>
      </p>
      <h3 v-if="summary.largest.length" class="mt-3 font-semibold">{{ t('attribution.largest') }}</h3>
      <NuxtLink
        v-for="l in summary.largest"
        :key="l.run_id + l.group"
        class="block underline"
        :to="{ path: localePath('/sessions/' + l.session_id), query: { run: l.run_id } }"
      >
        {{ t(`attribution.codes.${l.group}`) }} · {{ number(l.bytes) }} {{ t('attribution.unit') }} ·
        {{ l.run_id }}
      </NuxtLink>
      <p v-for="i in summary.inventory" :key="JSON.stringify(i)" class="mt-1">
        {{ t(`attribution.codes.${i.kind}`) }} · {{ t(`attribution.codes.${i.status}`) }} ·
        {{ i.name || t('attribution.known') }} · {{ number(i.runs) }}
      </p>
    </details>
  </section>
</template>
