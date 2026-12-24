<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft, ExternalLink } from '@lucide/vue'

// One decision record. Every text comes from a repository: the body shows through MarkdownText only.
const { t, locale } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const id = computed(() => String(route.params.id))
const query = useDecisionQuery(id)
const decision = computed(() => query.data.value ?? null)
const view = useViewState(query, () => (decision.value ? 1 : 0))
useHead({ title: () => decision.value?.title ?? t('nav.decisions') })

// Only a web address is a link.
const url = computed(() => (decision.value?.url.startsWith('https://') ? decision.value.url : null))
</script>

<template>
  <ViewFrame
    :title="decision?.title ?? t('nav.decisions')"
    :status="view"
    :error="query.error.value"
    empty-title=""
    empty-text=""
    class="max-w-3xl"
    @retry="query.refetch()"
  >
    <template #switch>
      <NuxtLink
        :to="{ path: localePath('/decisions'), query: route.query }"
        class="inline-flex min-h-6 items-center gap-1 self-start text-sm text-primary underline underline-offset-4"
      >
        <ArrowLeft class="size-3.5" aria-hidden="true" />
        {{ t('decisions.detail.all') }}
      </NuxtLink>
    </template>
    <template v-if="decision">
      <dl class="grid grid-cols-1 gap-x-6 gap-y-1 text-sm sm:grid-cols-[auto_1fr]">
        <dt class="text-muted-foreground">{{ t('decisions.detail.status') }}</dt>
        <dd class="flex flex-wrap items-center gap-2">
          <UiBadge :variant="decision.status === 'accepted' ? 'default' : 'outline'">
            {{ t(`decisions.status.${decision.status}`) }}
          </UiBadge>
          <UiBadge v-if="decision.scope === 'global'" variant="secondary">
            {{ t('decisions.scopeName.global') }}
          </UiBadge>
          <span class="text-muted-foreground tabular-nums">
            {{ t('decisions.detail.number', { number: decisionNumber(decision.number) }) }}
          </span>
        </dd>
        <dt class="text-muted-foreground">{{ t('decisions.detail.date') }}</dt>
        <dd>{{ decision.date ? formatDay(decision.date, locale) : t('decisions.detail.noDate') }}</dd>
        <dt class="text-muted-foreground">{{ t('decisions.detail.repository') }}</dt>
        <dd class="min-w-0 wrap-anywhere">{{ repositoryName(decision.repository_url) }}</dd>
        <template v-if="decision.superseded_by">
          <dt class="text-muted-foreground">{{ t('decisions.detail.supersededBy') }}</dt>
          <dd class="min-w-0 wrap-anywhere">{{ decision.superseded_by }}</dd>
        </template>
        <template v-if="decision.retired_to">
          <dt class="text-muted-foreground">{{ t('decisions.detail.retiredTo') }}</dt>
          <dd class="min-w-0 wrap-anywhere">{{ decision.retired_to }}</dd>
        </template>
      </dl>
      <UiButton v-if="url" as-child variant="outline" size="sm" class="self-start">
        <a :href="url" target="_blank" rel="noopener noreferrer">
          <ExternalLink />
          {{ t('decisions.detail.github') }}
        </a>
      </UiButton>
      <MarkdownText :source="decision.body" class="min-w-0 wrap-anywhere" />
    </template>
  </ViewFrame>
</template>
