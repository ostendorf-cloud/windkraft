<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'
import { ArrowLeft, ChevronDown, CircleAlert, RefreshCw } from '@lucide/vue'

// One initiative in one column: the idea, the conversation so far, and what waits for the person
// in this state. It reads the same API as every other client.
const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useInitiativeMutations()

const initiativeId = computed(() => String(route.params.id))
const query = useInitiativeQuery(initiativeId)
const initiative = computed(() => query.data.value)
const status = useViewState(query, () => (initiative.value ? 1 : 0))
const notFound = computed(() => {
  const error = query.error.value
  return error instanceof ApiError && error.code === 'not_found'
})

useHead({
  title: () =>
    initiative.value ? `#${initiative.value.number} ${initiative.value.title}` : t('initiatives.title'),
})

const openRound = computed(() => (initiative.value ? openQuestionRound(initiative.value) : null))
const approvedConcept = computed(() => {
  const current = initiative.value
  return current?.approval && current.concept?.version === current.approval.version ? current.concept : null
})
const approvedOpen = ref(false)

const canceling = ref(false)
async function cancel() {
  try {
    await mutations.cancel.mutateAsync(initiativeId.value)
    notify.success(t('initiatives.cancel.done'))
  } catch (error) {
    notify.failure(error)
  }
}

const heading = ref<HTMLElement | null>(null)
let focusedFor: string | null = null
watch(
  () => initiative.value?.id,
  async (id) => {
    if (!id || focusedFor === id) return
    focusedFor = id
    await nextTick()
    heading.value?.focus()
  },
  { immediate: true },
)
</script>

<template>
  <div class="mx-auto flex max-w-3xl flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath('/initiatives')">
          <ArrowLeft />
          {{ t('initiatives.back') }}
        </NuxtLink>
      </UiButton>
    </div>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-8 w-2/3" />
      <UiSkeleton class="h-24" />
      <UiSkeleton class="h-40" />
    </div>

    <UiEmpty v-else-if="status === 'error' && notFound" class="border border-dashed">
      <UiEmptyHeader>
        <UiEmptyTitle>{{ t('initiatives.notFound.title') }}</UiEmptyTitle>
        <UiEmptyDescription>{{ t('initiatives.notFound.text') }}</UiEmptyDescription>
      </UiEmptyHeader>
    </UiEmpty>

    <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertTitle>{{ t('states.error.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ t(describeFailure(query.error.value).messageKey) }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">
          <RefreshCw />
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>

    <template v-else-if="initiative">
      <header class="flex flex-col gap-3">
        <div class="flex items-start justify-between gap-3">
          <div class="flex min-w-0 flex-col gap-1">
            <p class="text-sm text-muted-foreground tabular-nums">
              {{ t('initiatives.number', { number: initiative.number }) }}
            </p>
            <h1 ref="heading" tabindex="-1" class="text-xl font-semibold break-words outline-none">
              {{ initiative.title }}
            </h1>
          </div>
          <InitiativeStateBadge :state="initiative.state" class="shrink-0" />
        </div>
        <section :aria-label="t('initiatives.idea')" class="flex flex-col gap-1">
          <h2 class="text-sm font-medium text-muted-foreground">{{ t('initiatives.idea') }}</h2>
          <p class="break-words whitespace-pre-wrap">{{ initiative.idea }}</p>
        </section>
      </header>

      <InitiativeTimeline :rounds="initiative.rounds" />

      <InitiativeAnswerForm
        v-if="initiative.state === 'asking' && openRound"
        :initiative-id="initiative.id"
        :round="openRound"
      />
      <UiAlert v-else-if="initiative.state === 'asking'" role="status">
        <UiAlertDescription>{{ t('initiatives.waiting') }}</UiAlertDescription>
      </UiAlert>

      <UiCard v-if="initiative.state === 'concept_ready' && initiative.concept">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">
            {{ t('initiatives.concept.title', { version: initiative.concept.version }) }}
          </h2>
        </UiCardHeader>
        <UiCardContent>
          <InitiativeConcept :concept="initiative.concept" />
        </UiCardContent>
      </UiCard>

      <template v-if="showsProgress(initiative.state)">
        <UiCollapsible v-if="approvedConcept && initiative.approval" v-model:open="approvedOpen">
          <UiCollapsibleTrigger as-child>
            <UiButton variant="outline" class="min-h-11 w-full justify-between">
              {{ t('initiatives.approved.title', { version: initiative.approval.version }) }}
              <ChevronDown :class="approvedOpen ? 'rotate-180' : ''" />
            </UiButton>
          </UiCollapsibleTrigger>
          <UiCollapsibleContent class="pt-4">
            <InitiativeConcept :concept="approvedConcept" />
          </UiCollapsibleContent>
        </UiCollapsible>
        <InitiativeProgress :initiative-id="initiative.id" />
      </template>

      <div v-if="!isFinalState(initiative.state)">
        <UiButton variant="outline" class="min-h-11" @click="canceling = true">
          {{ t('initiatives.cancel.button') }}
        </UiButton>
      </div>
      <ConfirmDialog
        v-model:open="canceling"
        :title="t('initiatives.cancel.title', { number: initiative.number })"
        :description="t('initiatives.cancel.description')"
        :confirm-label="t('initiatives.cancel.confirm')"
        :cancel-label="t('initiatives.cancel.keep')"
        :busy="mutations.cancel.isLoading.value"
        @confirm="cancel"
      />

      <InitiativeDecision
        v-if="initiative.state === 'concept_ready' && initiative.concept"
        :initiative-id="initiative.id"
        :concept="initiative.concept"
      />
    </template>
  </div>
</template>
