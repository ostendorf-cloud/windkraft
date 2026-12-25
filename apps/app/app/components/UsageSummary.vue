<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// All sessions of the range: the total tokens, the estimated cost and one bar split by agent program.
const props = defineProps<{
  sums: Schemas['UsageSums']
  agents: UsageLine[]
  /** The state of the read of the agents. */
  status: ViewStatus
  error?: unknown
}>()
const emit = defineEmits<{ retry: [] }>()

const { t, te } = useI18n()
const format = useFormat()

const tokens = computed(() => tokensOf(props.sums))
const uncosted = computed(() => uncostedRequests(props.sums))
const parts = computed(() => segments(props.agents.map((a) => ({ key: a.key, value: a.tokens }))))
const xOf = computed(() => new Map(parts.value.map((p) => [p.key, p])))
const agents = computed(() =>
  props.agents.map((agent) => ({
    agent,
    name: te(`usage.agent.${agent.key}`) ? t(`usage.agent.${agent.key}`) : agent.label,
    color: familyColor(agent.family),
  })),
)
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-summary">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.summary.title') }}</h2>
      <UiCardDescription>{{ t('usage.summary.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <dl class="grid grid-cols-2 gap-4">
        <div>
          <dt class="text-sm text-muted-foreground">{{ t('usage.summary.tokens') }}</dt>
          <dd class="text-2xl font-semibold tabular-nums" data-testid="usage-total-tokens">
            {{ format.number(tokens) }}
          </dd>
        </div>
        <div>
          <dt class="text-sm text-muted-foreground">{{ t('usage.summary.cost') }}</dt>
          <dd class="text-2xl font-semibold tabular-nums" data-testid="usage-total-cost">
            {{ format.cost(sums.cost_usd) }}
          </dd>
        </div>
      </dl>
      <ViewState :status="status" :error="error" :count="2" @retry="emit('retry')">
        <template v-if="agents.length > 0">
          <svg
            viewBox="0 0 100 8"
            preserveAspectRatio="none"
            class="h-3 w-full"
            aria-hidden="true"
            focusable="false"
          >
            <rect x="0" y="0" width="100" height="8" rx="2" class="fill-muted" />
            <rect
              v-for="agent in agents"
              :key="agent.agent.key"
              :x="xOf.get(agent.agent.key)?.x ?? 0"
              y="0"
              :width="xOf.get(agent.agent.key)?.width ?? 0"
              height="8"
              :fill="agent.color"
            />
          </svg>
          <ul class="flex flex-col gap-2 text-sm" data-testid="usage-agents">
            <li
              v-for="agent in agents"
              :key="agent.agent.key"
              class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1"
            >
              <span class="flex items-center gap-2 font-medium">
                <span
                  class="inline-block size-3 rounded-sm"
                  :style="{ backgroundColor: agent.color }"
                  aria-hidden="true"
                />
                {{ agent.name }}
              </span>
              <span class="text-muted-foreground tabular-nums">
                {{
                  t('usage.summary.line', {
                    tokens: format.number(agent.agent.tokens),
                    cost: format.cost(agent.agent.cost),
                  })
                }}<template v-if="costIsEstimated(agent.agent.sums)"> · {{ t('usage.estimated') }}</template>
              </span>
            </li>
          </ul>
        </template>
      </ViewState>
      <p class="text-sm text-muted-foreground" data-testid="usage-cost-note">{{ t('usage.summary.note') }}</p>
      <p v-if="costIsEstimated(sums)" class="text-sm text-muted-foreground" data-testid="usage-estimated">
        {{
          t('usage.summary.estimated', {
            count: format.number(sums.estimated_requests),
            requests: format.number(sums.requests),
          })
        }}
      </p>
      <p v-if="uncosted > 0" class="text-sm text-muted-foreground" data-testid="usage-uncosted">
        {{ t('usage.summary.uncosted', { count: format.number(uncosted) }) }}
      </p>
    </UiCardContent>
  </UiCard>
</template>
