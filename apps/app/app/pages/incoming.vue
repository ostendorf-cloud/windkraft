<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { incomingStates, type Schemas } from '@windkraft/api-client'
import { ExternalLink } from '@lucide/vue'

// The issues of the sources. A waiting item needs a decision. The text of an issue comes from outside: it is
// shown as plain text, never as HTML or Markdown.
const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('nav.incoming') })

const stateParam = useQueryParam('state')
const state = computed<Schemas['IncomingState'] | undefined>(
  () => incomingStates.find((s) => s === stateParam.value) ?? 'waiting',
)
const stateModel = computed({
  get: () => state.value ?? 'waiting',
  set: (value: string) => {
    stateParam.value = value === 'waiting' ? null : value
  },
})
const stateOptions = computed(() =>
  incomingStates.map((s) => ({ value: s, label: t(`incoming.state.${s}`) })),
)

const { query, items, waiting } = useIncomingListQuery(state)
const status = useViewState(query, () => items.value.length)
const busy = ref<string | null>(null)

async function decide(item: Schemas['IncomingItem'], action: 'accept' | 'ignore') {
  busy.value = item.id
  try {
    if (action === 'accept') {
      await mutations.acceptIncoming.mutateAsync(item.id)
      notify.success(t('incoming.accepted'))
    } else {
      await mutations.ignoreIncoming.mutateAsync(item.id)
      notify.success(t('incoming.ignored'))
    }
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = null
  }
}
</script>

<template>
  <ViewFrame
    :title="waiting > 0 ? t('incoming.titleWithCount', { count: waiting }) : t('nav.incoming')"
    :status="status"
    :error="query.error.value"
    :empty-title="t(`incoming.empty.${state}.title`)"
    :empty-text="t(`incoming.empty.${state}.text`)"
    @retry="query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="stateModel" :label="t('filters.state')" :options="stateOptions" />
    </template>
    <template #empty-action>
      <UiButton as-child variant="outline">
        <NuxtLink :to="localePath('/settings')">{{ t('incoming.empty.action') }}</NuxtLink>
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="item in items" :key="item.id">
        <UiCard>
          <UiCardContent class="flex min-w-0 flex-col gap-3 wrap-anywhere">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="min-w-0">
                <h2 class="font-medium">{{ item.title }}</h2>
                <p class="text-sm text-muted-foreground">
                  {{ item.source_name }} · {{ item.number_label }}
                  <template v-if="item.author"> · {{ t('incoming.by', { author: item.author }) }}</template>
                </p>
              </div>
              <UiBadge variant="outline">{{ t(`incoming.state.${item.state}`) }}</UiBadge>
            </div>
            <p v-if="item.body" class="line-clamp-3 text-sm whitespace-pre-wrap">
              {{ item.body }}
            </p>
            <ul v-if="item.labels.length > 0" :aria-label="t('incoming.labels')" class="flex flex-wrap gap-1">
              <li v-for="l in item.labels" :key="l" class="max-w-full">
                <UiBadge variant="secondary" class="max-w-full shrink whitespace-normal">{{ l }}</UiBadge>
              </li>
            </ul>
            <div class="flex flex-wrap items-center gap-2">
              <UiButton
                v-if="item.state === 'waiting'"
                size="sm"
                :disabled="busy === item.id"
                :aria-label="t('incoming.startLabel', { title: item.title })"
                @click="decide(item, 'accept')"
              >
                {{ t('incoming.start') }}
              </UiButton>
              <UiButton
                v-if="item.state === 'waiting'"
                size="sm"
                variant="outline"
                :disabled="busy === item.id"
                :aria-label="t('incoming.ignoreLabel', { title: item.title })"
                @click="decide(item, 'ignore')"
              >
                {{ t('incoming.ignore') }}
              </UiButton>
              <UiButton v-if="item.task_id" as-child size="sm" variant="outline">
                <NuxtLink :to="localePath(`/tasks/${item.task_id}`)">{{ t('incoming.openTask') }}</NuxtLink>
              </UiButton>
              <UiButton v-if="safeIssueUrl(item.url)" as-child size="sm" variant="ghost">
                <a :href="safeIssueUrl(item.url) ?? undefined" target="_blank" rel="noopener noreferrer">
                  {{ t('incoming.openIssue') }}
                  <ExternalLink />
                  <span class="sr-only">{{ t('incoming.newTab') }}</span>
                </a>
              </UiButton>
            </div>
          </UiCardContent>
        </UiCard>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
