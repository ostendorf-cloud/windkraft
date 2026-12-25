<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { useConceptQuery } from '../composables/useQueries'

// CONCEPT.md of the chosen project, with when it was read and what was left out. Every text comes from
// a repository: the concept shows through MarkdownText only.
const props = defineProps<{ query: ReturnType<typeof useConceptQuery> }>()
const { t } = useI18n()
const format = useFormat()

const data = computed(() => props.query.data.value)
</script>

<template>
  <UiCard role="region" :aria-label="t('decisions.concept.title')" class="min-w-0">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('decisions.concept.title') }}</h2>
      <UiCardDescription v-if="data?.indexed_at" class="wrap-anywhere">
        {{
          t('decisions.concept.read', {
            time: format.dateTime(data.indexed_at),
            commit: data.commit?.slice(0, 7) ?? '',
          })
        }}
      </UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex min-w-0 flex-col gap-4 wrap-anywhere">
      <div v-if="query.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-16" />
      </div>
      <UiAlert v-else-if="!data" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>
          <p>{{ t(describeFailure(query.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">
            {{ t('states.error.retry') }}
          </UiButton>
        </UiAlertDescription>
      </UiAlert>
      <p v-else-if="!data.indexed_at" class="text-sm text-muted-foreground">
        {{ t('decisions.concept.noIndex') }}
      </p>
      <template v-else>
        <!-- A long concept scrolls in its own box, so that the records stay near. -->
        <div
          v-if="data.concept"
          tabindex="0"
          role="group"
          :aria-label="t('decisions.concept.title')"
          class="max-h-96 min-w-0 overflow-y-auto"
        >
          <MarkdownText :source="data.concept" />
        </div>
        <p v-else class="text-sm text-muted-foreground">{{ t('decisions.concept.none') }}</p>
        <div v-if="data.skipped?.length" class="flex flex-col gap-2">
          <h3 class="text-sm font-semibold">{{ t('decisions.concept.skipped') }}</h3>
          <ul class="flex flex-col gap-2 text-sm">
            <li v-for="file in data.skipped" :key="file.path">
              <p class="font-mono">{{ file.path }}</p>
              <p class="text-muted-foreground">{{ t(`decisions.skipReason.${file.reason}`) }}</p>
            </li>
          </ul>
        </div>
      </template>
    </UiCardContent>
  </UiCard>
</template>
