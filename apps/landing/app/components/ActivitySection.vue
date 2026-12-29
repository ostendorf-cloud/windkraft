<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { formatActivityCount } from '../../shared/activity'

const { t, locale } = useI18n()
const { activity } = useRuntimeConfig().public
const merged = computed(() => formatActivityCount(activity.mergedPullRequests, locale.value))
const repositories = computed(() => formatActivityCount(activity.repositories, locale.value))
</script>

<template>
  <section v-if="merged || repositories" aria-labelledby="activity" class="px-4 py-16 sm:px-6">
    <SectionHeading id="activity" :title="t('activity.title')" />
    <dl class="mx-auto mt-8 flex max-w-3xl flex-wrap justify-center gap-4 text-center">
      <div v-if="merged" class="flex w-72 max-w-full flex-col-reverse rounded-xl border border-border p-6">
        <dt class="mt-2 text-muted-foreground">{{ t('activity.merged') }}</dt>
        <dd class="text-4xl font-semibold tabular-nums">{{ merged }}</dd>
      </div>
      <div
        v-if="repositories"
        class="flex w-72 max-w-full flex-col-reverse rounded-xl border border-border p-6"
      >
        <dt class="mt-2 text-muted-foreground">{{ t('activity.repositories') }}</dt>
        <dd class="text-4xl font-semibold tabular-nums">{{ repositories }}</dd>
      </div>
    </dl>
  </section>
</template>
