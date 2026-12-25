<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ExternalLink } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// Who is responsible for a task and where it stands, from `handover` of the task.
const props = defineProps<{ task: Schemas['Task']; level: 'h2' | 'h3' }>()

const { t } = useI18n()
const format = useFormat()
const handover = computed(() => props.task.handover)

// Only an https address becomes a link.
const links = computed(() =>
  (
    [
      [
        'pullRequest',
        handover.value.pull_request_url,
        t('task.field.pullRequest'),
        t('task.detail.pullRequest'),
      ],
      ['release', handover.value.release_url, t('task.handover.release'), t('task.handover.openRelease')],
      [
        'deployment',
        handover.value.deployment_url,
        t('task.handover.deployment'),
        t('task.handover.openDeployment'),
      ],
    ] as const
  ).flatMap(([key, url, name, text]) => (url && /^https:\/\//.test(url) ? [{ key, url, name, text }] : [])),
)

const usage = computed(() => {
  const sums = handover.value.usage
  if (!sums) return null
  const cost = format.cost(sums.cost_usd)
  const line = t('task.handover.usageLine', {
    cost:
      sums.costed_requests < sums.requests ? t('usage.approxPartial', { cost }) : t('usage.approx', { cost }),
    time: format.duration(sums.run_seconds),
  })
  return costIsEstimated(sums) ? `${line} · ${t('usage.estimated')}` : line
})

const rules = computed(() => {
  const { workflow_revision: revision, release } = handover.value.rules ?? {}
  return [
    revision == null ? null : t('task.handover.revision', { revision }),
    release == null ? null : t('task.handover.writtenBy', { release }),
  ]
    .filter(Boolean)
    .join(' · ')
})
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('task.handover.title')" data-testid="task-handover">
    <component :is="level" class="text-sm font-semibold">{{ t('task.handover.title') }}</component>
    <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-3 text-sm">
      <dt class="text-muted-foreground">{{ t('task.handover.runner') }}</dt>
      <dd class="min-w-0 wrap-anywhere">
        <template v-if="handover.runner_id">
          {{ task.runner_name }}
          <span v-if="handover.lease !== null" class="text-muted-foreground">
            · {{ t('task.handover.lease', { lease: handover.lease }) }}
          </span>
        </template>
        <span v-else class="text-muted-foreground">{{ t('task.handover.noRunner') }}</span>
      </dd>
      <dt class="text-muted-foreground">{{ t('task.handover.lastStep') }}</dt>
      <dd class="min-w-0 wrap-anywhere">
        <template v-if="handover.last_step">
          {{ handover.last_step.name }}
          <span class="text-muted-foreground">· {{ format.dateTime(handover.last_step.finished_at) }}</span>
        </template>
        <span v-else class="text-muted-foreground">{{ t('task.handover.none') }}</span>
      </dd>
      <dt class="text-muted-foreground">{{ t('task.field.branch') }}</dt>
      <dd class="min-w-0 break-all">
        <code class="font-mono text-sm">{{ task.branch }}</code>
        <span v-if="!task.branch_pushed" class="text-sm text-muted-foreground">
          ({{ t('task.field.branchNotPushed') }})
        </span>
        <span v-if="handover.pushed_commit" class="block text-muted-foreground">
          {{ t('task.handover.commit') }}
          <code class="font-mono" :title="handover.pushed_commit">{{
            handover.pushed_commit.slice(0, 12)
          }}</code>
        </span>
      </dd>
      <dt class="text-muted-foreground">{{ t('task.usage.title') }}</dt>
      <dd class="min-w-0 tabular-nums wrap-anywhere">
        <template v-if="usage">{{ usage }}</template>
        <span v-else class="text-muted-foreground">{{ t('task.handover.none') }}</span>
      </dd>
      <template v-for="link in links" :key="link.key">
        <dt class="text-muted-foreground">{{ link.name }}</dt>
        <dd class="min-w-0">
          <a
            :href="link.url"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 text-primary underline underline-offset-4"
          >
            {{ link.text }}
            <ExternalLink class="size-3.5" aria-hidden="true" />
          </a>
        </dd>
      </template>
      <template v-if="rules">
        <dt class="text-muted-foreground">{{ t('task.handover.rules') }}</dt>
        <dd class="min-w-0 wrap-anywhere">{{ rules }}</dd>
      </template>
    </dl>
  </section>
</template>
