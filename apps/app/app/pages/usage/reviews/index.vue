<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'

const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('usageReview.title') })

const reviews = useUsageReviewsQuery()
const status = useViewState(reviews.query, () => reviews.items.value.length)
// At most one review is open, and it is the newest or older than every finished one.
const open = computed(() => reviews.items.value.some(isOpenReview))

const range = ref<string>(defaultReviewRange)
const rangeOptions = computed(() =>
  reviewRanges.map((value) => ({ value, label: t(`usageReview.range.${value}`) })),
)
const busy = ref(false)

async function start() {
  if (!isReviewRange(range.value)) return
  busy.value = true
  try {
    await mutations.requestUsageReview.mutateAsync(reviewRequest(range.value, new Date()))
    notify.success(t('usageReview.started'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ViewFrame
    :title="t('usageReview.title')"
    :status="status"
    :error="reviews.query.error.value"
    :empty-title="t('usageReview.empty.title')"
    :empty-text="t('usageReview.empty.text')"
    @retry="reviews.query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="range" :label="t('usageReview.rangeLabel')" :options="rangeOptions" />
      <UiButton :disabled="busy || open" @click="start">{{ t('usageReview.start') }}</UiButton>
    </template>
    <template #switch>
      <div class="flex flex-col gap-2">
        <div>
          <UiButton as-child variant="ghost" size="sm">
            <NuxtLink :to="localePath('/usage')">
              <ArrowLeft />
              {{ t('usageReview.toUsage') }}
            </NuxtLink>
          </UiButton>
        </div>
        <p class="max-w-3xl text-sm text-muted-foreground">{{ t('usageReview.text') }}</p>
        <p v-if="open" class="text-sm text-muted-foreground" role="status">{{ t('usageReview.open') }}</p>
      </div>
    </template>
    <template #empty-action>
      <UiButton :disabled="busy" @click="start">{{ t('usageReview.start') }}</UiButton>
    </template>

    <ul class="flex flex-col gap-2" :aria-label="t('usageReview.listLabel')">
      <li v-for="review in reviews.items.value" :key="review.id" class="min-w-0">
        <UiItem as-child variant="outline">
          <NuxtLink :to="localePath(`/usage/reviews/${review.id}`)">
            <UiItemContent class="min-w-0">
              <UiItemTitle class="w-full min-w-0 tabular-nums">
                {{
                  t('usageReview.of', {
                    from: format.dateTime(review.from),
                    to: format.dateTime(review.to),
                  })
                }}
              </UiItemTitle>
              <UiItemDescription class="line-clamp-none wrap-anywhere">
                {{
                  review.requested_by
                    ? t('usageReview.requestedBy', { user: review.requested_by })
                    : t('usageReview.weekly')
                }}
                <template v-if="review.state === 'done'">
                  · {{ t('usageReview.findings', review.findings.length) }}
                </template>
              </UiItemDescription>
              <p v-if="review.findings[0]" class="text-sm wrap-anywhere">
                <span class="text-muted-foreground">{{ t('usageReview.largest') }}: </span>
                {{ review.findings[0].title }}
              </p>
              <p v-else-if="review.failure_detail" class="text-sm wrap-anywhere text-muted-foreground">
                {{ review.failure_detail }}
              </p>
            </UiItemContent>
            <UiItemActions class="shrink-0">
              <UsageReviewStateBadge :state="review.state" />
            </UiItemActions>
          </NuxtLink>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="reviews.query.hasNextPage.value"
      :loading="reviews.query.asyncStatus.value === 'loading'"
      @more="reviews.query.loadNextPage()"
    />
  </ViewFrame>
</template>
