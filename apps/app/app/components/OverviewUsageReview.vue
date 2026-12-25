<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The newest usage review: its range and the largest waste it names, or that it runs or failed. An
// installation without a review shows nothing here.
const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const id = useId()

const reviews = useUsageReviewsQuery()
const review = computed(() => reviews.items.value[0] ?? null)
const failed = computed(() => !!reviews.query.error.value && !review.value)
</script>

<template>
  <LoadError
    v-if="failed"
    :error="reviews.query.error.value"
    :title="t('overview.review.failed')"
    @retry="reviews.query.refetch()"
  />
  <section
    v-else-if="review"
    class="flex min-w-0 flex-col gap-3"
    :aria-labelledby="id"
    data-testid="overview-usage-review"
  >
    <header class="flex flex-wrap items-end justify-between gap-3">
      <h2 :id="id" class="text-lg font-semibold">{{ t('overview.review.title') }}</h2>
      <NuxtLink :to="localePath('/usage/reviews')" class="text-sm underline">{{
        t('overview.review.all')
      }}</NuxtLink>
    </header>
    <UiItem as-child variant="outline">
      <NuxtLink :to="localePath(`/usage/reviews/${review.id}`)">
        <UiItemContent class="min-w-0">
          <UiItemTitle class="w-full min-w-0 tabular-nums">
            {{ t('usageReview.of', { from: format.dateTime(review.from), to: format.dateTime(review.to) }) }}
          </UiItemTitle>
          <p v-if="review.findings[0]" class="text-sm wrap-anywhere">
            <span class="text-muted-foreground">{{ t('usageReview.largest') }}: </span>
            {{ review.findings[0].title }}
          </p>
          <UiItemDescription v-else class="line-clamp-none wrap-anywhere">
            <template v-if="review.state === 'done'">{{ t('usageReview.wastes.none') }}</template>
            <template v-else-if="review.state === 'failed'">{{ review.failure_detail }}</template>
            <template v-else>{{ t(`usageReview.${review.state}`) }}</template>
          </UiItemDescription>
          <span class="sr-only">{{ t('overview.review.link') }}</span>
        </UiItemContent>
        <UiItemActions class="shrink-0">
          <UsageReviewStateBadge :state="review.state" />
        </UiItemActions>
      </NuxtLink>
    </UiItem>
  </section>
</template>
