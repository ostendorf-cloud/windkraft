<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One review: its state, the totals of the range, the wastes it names and what it used itself. Every number
// comes from the input the server computed. The texts of the agent are shown as plain text, in English.
const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const format = useFormat()
const label = useEnumLabel()

const id = computed(() => String(route.params.id))
const query = useUsageReviewQuery(id)
const review = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (review.value ? 1 : 0))
useHead({ title: () => t('usageReview.title') })

const totals = computed(() => review.value?.numbers?.totals ?? null)
const accounts = computed(() => review.value?.numbers?.accounts ?? [])

const personWait = computed(() => review.value?.numbers?.person_wait ?? null)

const chosen = ref<Schemas['UsageReviewFinding'] | null>(null)
</script>

<template>
  <ViewFrame
    :title="
      review
        ? t('usageReview.of', { from: format.dateTime(review.from), to: format.dateTime(review.to) })
        : t('usageReview.title')
    "
    :back="{ to: localePath('/usage/reviews'), label: t('usageReview.back') }"
    :status="status"
    shape="detail"
    :error="query.error.value"
    :empty-title="t('usageReview.empty.title')"
    :empty-text="t('usageReview.empty.text')"
    @retry="query.refetch()"
  >
    <template v-if="review">
      <div class="flex flex-wrap items-center gap-2 text-sm text-muted-foreground" role="status">
        <UsageReviewStateBadge :state="review.state" />
        <span class="min-w-0 wrap-anywhere">{{
          review.requested_by
            ? t('usageReview.requestedBy', { user: review.requested_by })
            : t('usageReview.weekly')
        }}</span>
        <span v-if="review.state === 'waiting'">{{ t('usageReview.waiting') }}</span>
        <span v-if="review.state === 'running'">{{ t('usageReview.running') }}</span>
      </div>
      <UiAlert v-if="review.state === 'failed' && review.failure_detail" variant="destructive" role="alert">
        <UiAlertDescription class="min-w-0 wrap-anywhere">{{ review.failure_detail }}</UiAlertDescription>
      </UiAlert>
      <!-- An open review keeps why its last attempt ended, and it has not failed. -->
      <p v-else-if="review.failure_detail" class="text-sm text-muted-foreground wrap-anywhere">
        {{ t('usageReview.lastAttempt', { detail: review.failure_detail }) }}
      </p>

      <div v-if="review.comment" class="flex min-w-0 flex-col gap-1">
        <h2 class="text-lg font-semibold">{{ t('usageReview.comment') }}</h2>
        <p class="max-w-3xl text-sm whitespace-pre-wrap wrap-anywhere">{{ review.comment }}</p>
      </div>

      <p v-if="totals || review.usage.runs > 0" class="max-w-3xl text-sm text-muted-foreground">
        {{ t('usage.estimateNote') }}
      </p>

      <UsageAttribution v-if="review.numbers?.summary" :summary="review.numbers.summary" />
      <UiCard v-if="totals" class="min-w-0" data-testid="review-totals">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('usageReview.totals.title') }}</h2>
        </UiCardHeader>
        <UiCardContent class="flex flex-col gap-4">
          <dl class="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <div>
              <dt class="text-sm text-muted-foreground">{{ t('usageReview.totals.tokens') }}</dt>
              <dd class="text-2xl font-semibold tabular-nums">
                {{ format.number(totals.total_tokens ?? 0) }}
              </dd>
            </div>
            <div>
              <dt class="text-sm text-muted-foreground">{{ t('usageReview.totals.cost') }}</dt>
              <dd class="text-2xl font-semibold tabular-nums">{{ format.cost(totals.cost_usd ?? 0) }}</dd>
            </div>
            <div>
              <dt class="text-sm text-muted-foreground">{{ t('usageReview.totals.runs') }}</dt>
              <dd class="text-2xl font-semibold tabular-nums">{{ format.number(totals.runs ?? 0) }}</dd>
            </div>
          </dl>
          <template v-if="accounts.length">
            <h3 class="text-sm font-medium">{{ t('usageReview.totals.accounts') }}</h3>
            <div class="grid gap-2 lg:grid-cols-2">
              <UsageReviewRow v-for="row in accounts" :key="row.id" :row="row" />
            </div>
          </template>
          <p v-if="totals.runs_without_usage !== undefined" class="text-sm text-muted-foreground">
            {{ t('usageReview.totals.noUsage', { count: format.number(totals.runs_without_usage) }) }}
          </p>
          <p v-if="review.numbers?.missing_signals" class="text-sm text-muted-foreground">
            {{
              t('usageReview.totals.missingSignals', {
                count: format.number(review.numbers.missing_signals),
              })
            }}
          </p>
        </UiCardContent>
      </UiCard>

      <UiCard v-if="personWait" class="min-w-0" data-testid="review-person-wait">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('usageReview.personWait.title') }}</h2>
        </UiCardHeader>
        <UiCardContent class="flex min-w-0 flex-col gap-4 text-sm">
          <p v-if="personWait.done_tasks === 0">{{ t('usageReview.personWait.none') }}</p>
          <template v-else>
            <dl class="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <div>
                <dt class="text-muted-foreground">{{ t('usageReview.personWait.total') }}</dt>
                <dd class="text-2xl font-semibold tabular-nums">
                  {{
                    personWait.seconds === null
                      ? t('usageReview.personWait.notRecorded')
                      : format.minutes(waitMinutes(personWait.seconds))
                  }}
                </dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('usageReview.personWait.done') }}</dt>
                <dd class="text-2xl font-semibold tabular-nums">
                  {{ format.number(personWait.done_tasks) }}
                </dd>
              </div>
            </dl>
            <template v-if="personWait.tasks.length">
              <h3 class="font-medium">{{ t('usageReview.personWait.longest') }}</h3>
              <ul class="flex min-w-0 flex-col gap-1">
                <li
                  v-for="task in personWait.tasks"
                  :key="task.task_id"
                  :data-layout-record="`waiting-${task.task_id}`"
                  class="flex min-w-0 flex-wrap gap-x-2"
                >
                  <NuxtLink
                    :to="localePath(`/tasks/${task.task_id}`)"
                    class="min-w-0 underline wrap-anywhere"
                  >
                    #{{ task.task_number }} {{ task.name }}
                  </NuxtLink>
                  <span class="text-muted-foreground tabular-nums">{{
                    format.minutes(waitMinutes(task.seconds))
                  }}</span>
                </li>
              </ul>
            </template>
            <p v-if="personWait.unknown_tasks > 0" class="text-muted-foreground">
              {{ t('usageReview.personWait.unknown', { count: format.number(personWait.unknown_tasks) }) }}
            </p>
          </template>
          <p class="text-muted-foreground">{{ t('usageReview.personWait.difference') }}</p>
          <div>
            <UiButton as-child variant="outline" size="sm">
              <NuxtLink :to="localePath({ path: '/activity', query: { view: 'hold-ups' } })">{{
                t('usageReview.personWait.holdUps')
              }}</NuxtLink>
            </UiButton>
          </div>
        </UiCardContent>
      </UiCard>

      <section v-if="review.state === 'done'" class="flex min-w-0 flex-col gap-3" aria-labelledby="wastes">
        <h2 id="wastes" class="text-lg font-semibold">{{ t('usageReview.wastes.title') }}</h2>
        <p v-if="review.findings.length === 0" class="text-sm text-muted-foreground">
          {{ t('usageReview.wastes.none') }}
        </p>
        <template v-else>
          <p class="text-sm text-muted-foreground">{{ t('usageReview.wastes.overlap') }}</p>
          <ol class="flex flex-col gap-4">
            <li
              v-for="finding in review.findings"
              :key="finding.number"
              :data-layout-record="`finding-${finding.number}`"
              :data-layout-rows="finding.task ? 'filed' : undefined"
              class="min-w-0"
            >
              <UiCard class="min-w-0" data-testid="review-finding">
                <UiCardHeader>
                  <h3 class="min-w-0 leading-snug font-semibold wrap-anywhere">
                    {{ finding.number }}. {{ finding.title }}
                  </h3>
                </UiCardHeader>
                <UiCardContent class="flex min-w-0 flex-col gap-3">
                  <UsageReviewRow v-for="row in finding.refs" :key="row.id" :row="row" />
                  <div class="min-w-0 text-sm">
                    <p class="font-medium">{{ t('usageReview.wastes.cause') }}</p>
                    <p class="whitespace-pre-wrap wrap-anywhere">{{ finding.cause }}</p>
                  </div>
                  <div class="min-w-0 text-sm">
                    <p class="font-medium">{{ t('usageReview.wastes.proposal') }}</p>
                    <UiBadge variant="secondary">{{
                      t(`usageReview.kind.${finding.proposal.kind}`)
                    }}</UiBadge>
                    <p class="mt-1 font-medium wrap-anywhere">{{ finding.proposal.title }}</p>
                    <p class="whitespace-pre-wrap wrap-anywhere">{{ finding.proposal.text }}</p>
                  </div>
                  <p v-if="finding.task" class="flex min-w-0 flex-wrap items-center gap-2 text-sm">
                    <span class="font-medium">{{ t('usageReview.wastes.task') }}</span>
                    <NuxtLink
                      :to="localePath(`/tasks/${finding.task.id}`)"
                      class="min-w-0 underline wrap-anywhere"
                    >
                      #{{ finding.task.number }} {{ finding.task.title }}
                    </NuxtLink>
                    <UiBadge variant="outline">{{ label('task.state', finding.task.state) }}</UiBadge>
                  </p>
                  <div v-else>
                    <UiButton variant="outline" @click="chosen = finding">{{
                      t('usageReview.wastes.create')
                    }}</UiButton>
                  </div>
                </UiCardContent>
              </UiCard>
            </li>
          </ol>
        </template>
      </section>

      <UiCard class="min-w-0" data-testid="review-usage">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('usageReview.own.title') }}</h2>
        </UiCardHeader>
        <UiCardContent class="flex flex-col gap-2 text-sm">
          <p v-if="review.usage.runs === 0">{{ t('usageReview.own.none') }}</p>
          <template v-else>
            <p>
              {{
                t('usageReview.own.line', {
                  runs: format.number(review.usage.runs),
                  tokens: format.number(reviewTokens(review.usage)),
                  cost: format.cost(review.usage.cost_usd),
                })
              }}
            </p>
            <p v-if="review.usage.runs_without_usage > 0" class="text-muted-foreground">
              {{ t('usageReview.own.noUsage', { count: format.number(review.usage.runs_without_usage) }) }}
            </p>
          </template>
          <div v-if="review.session_id">
            <UiButton as-child variant="outline" size="sm">
              <NuxtLink :to="localePath(`/sessions/${review.session_id}`)">{{
                t('usageReview.own.session')
              }}</NuxtLink>
            </UiButton>
          </div>
        </UiCardContent>
      </UiCard>
    </template>

    <template #dialogs>
      <UsageReviewTaskDialog :review="id" :finding="chosen" @close="chosen = null" />
    </template>
  </ViewFrame>
</template>
