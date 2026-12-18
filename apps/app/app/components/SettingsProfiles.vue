<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The agent profiles: which agent and model an agent step runs.
const { t } = useI18n()
const { query, items } = useAgentProfileListQuery()
const status = useViewState(query, () => items.value.length)

const creating = ref(false)
const editing = ref<Schemas['AgentProfile'] | null>(null)
const editOpen = computed({
  get: () => editing.value !== null,
  set: (value: boolean) => {
    if (!value) editing.value = null
  },
})
</script>

<template>
  <section class="flex flex-col gap-4" :aria-label="t('profile.title')">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-base font-semibold">{{ t('profile.title') }}</h2>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('profile.create.button') }}
      </UiButton>
    </div>
    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-2">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton v-for="n in 3" :key="n" class="h-14" />
    </div>
    <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
      <UiAlertDescription>
        <p>{{ t(describeFailure(query.error.value).messageKey) }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <UiEmpty v-else-if="status === 'empty'" class="border border-dashed">
      <UiEmptyHeader>
        <UiEmptyTitle>{{ t('profile.empty.title') }}</UiEmptyTitle>
        <UiEmptyDescription>{{ t('profile.empty.text') }}</UiEmptyDescription>
      </UiEmptyHeader>
      <UiEmptyContent>
        <UiButton @click="creating = true">
          <Plus />
          {{ t('profile.create.button') }}
        </UiButton>
      </UiEmptyContent>
    </UiEmpty>
    <ul v-else class="flex flex-col gap-2">
      <li v-for="profile in items" :key="profile.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent>
            <UiItemTitle class="font-mono">{{ profile.name }}</UiItemTitle>
            <UiItemDescription class="line-clamp-none">
              {{ profile.agent_type }} · {{ profile.model }}
              <template v-if="profile.arguments.length"> · {{ profile.arguments.join(' ') }}</template>
            </UiItemDescription>
          </UiItemContent>
          <UiItemActions>
            <UiButton variant="outline" size="sm" @click="editing = profile">{{
              t('profile.edit.button')
            }}</UiButton>
          </UiItemActions>
        </UiItem>
      </li>
    </ul>
    <ProfileDialog v-model:open="creating" />
    <ProfileDialog v-if="editing" :key="editing.id" v-model:open="editOpen" :profile="editing" />
  </section>
</template>
