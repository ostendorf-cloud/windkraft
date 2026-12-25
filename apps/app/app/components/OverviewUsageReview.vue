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

const summary = computed(() => {
  const value = review.value
  if (!value) return null
  if (value.findings[0]) return `${t('usageReview.largest')}: ${value.findings[0].title}`
  if (value.state === 'done') return t('usageReview.wastes.none')
  if (value.state === 'failed') return value.failure_detail
  return t(`usageReview.${value.state}`)
})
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
    <ListRow
      :to="localePath(`/usage/reviews/${review.id}`)"
      :title="t('usageReview.of', { from: format.dateTime(review.from), to: format.dateTime(review.to) })"
      :line="[summary]"
      clamp
    >
      <template #badges>
        <UsageReviewStateBadge :state="review.state" />
        <span class="sr-only">{{ t('overview.review.link') }}</span>
      </template>
    </ListRow>
  </section>
</template>
