<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('usageReview.title') })

const reviews = useUsageReviewsQuery()
const status = useViewState(reviews.query, () => reviews.items.value.length)
// At most one review is open, and it is the newest one.
const open = computed(() => reviews.items.value.some(isOpenReview))

const range = ref<string>(defaultReviewRange)
const rangeOptions = computed(() =>
  reviewRanges.map((value) => ({ value, label: t(`usageReview.range.${value}`) })),
)
const busy = ref(false)

async function start() {
  if (busy.value) return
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
    :back="{ to: localePath('/usage'), label: t('usageReview.toUsage') }"
    :status="status"
    :error="reviews.query.error.value"
    :empty-title="t('usageReview.empty.title')"
    :empty-text="t('usageReview.empty.text')"
    @retry="reviews.query.refetch()"
  >
    <template #action>
      <PendingButton :pending="busy" :disabled="open" @click="start">{{
        t('usageReview.start')
      }}</PendingButton>
    </template>
    <template #intro>
      <p>{{ t('usageReview.text') }}</p>
    </template>
    <template #filters>
      <FilterSelect v-model="range" :label="t('usageReview.rangeLabel')" :options="rangeOptions" />
    </template>
    <template #switch>
      <p v-if="open" class="text-sm text-muted-foreground" role="status">{{ t('usageReview.open') }}</p>
    </template>
    <template #empty-action>
      <PendingButton :pending="busy" @click="start">{{ t('usageReview.start') }}</PendingButton>
    </template>

    <ul class="flex flex-col gap-2" :aria-label="t('usageReview.listLabel')">
      <li v-for="review in reviews.items.value" :key="review.id" class="min-w-0">
        <ListRow
          :to="localePath(`/usage/reviews/${review.id}`)"
          :title="t('usageReview.of', { from: format.dateTime(review.from), to: format.dateTime(review.to) })"
          :line="[
            review.requested_by
              ? t('usageReview.requestedBy', { user: review.requested_by })
              : t('usageReview.weekly'),
            review.state === 'done' && t('usageReview.findings', review.findings.length),
            review.findings[0]
              ? `${t('usageReview.largest')}: ${review.findings[0].title}`
              : review.failure_detail,
          ]"
        >
          <template #badges>
            <UsageReviewStateBadge :state="review.state" />
          </template>
        </ListRow>
      </li>
    </ul>
    <LoadMore
      :visible="reviews.query.hasNextPage.value"
      :loading="reviews.query.asyncStatus.value === 'loading'"
      @more="reviews.query.loadNextPage()"
    />
  </ViewFrame>
</template>
