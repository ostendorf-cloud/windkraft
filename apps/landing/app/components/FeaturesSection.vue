<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  ChartColumn,
  Gauge,
  Inbox,
  Layers,
  ListOrdered,
  MessagesSquare,
  Server,
  SquareTerminal,
} from '@lucide/vue'

// The seven things windkraft does. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const features = [
  { icon: MessagesSquare, title: 'features.conversation.title', text: 'features.conversation.text' },
  { icon: ListOrdered, title: 'features.workflows.title', text: 'features.workflows.text' },
  { icon: Server, title: 'features.runners.title', text: 'features.runners.text' },
  { icon: Inbox, title: 'features.inbox.title', text: 'features.inbox.text' },
  { icon: SquareTerminal, title: 'features.terminal.title', text: 'features.terminal.text' },
  { icon: ChartColumn, title: 'features.usage.title', text: 'features.usage.text' },
  { icon: Gauge, title: 'features.scheduler.title', text: 'features.scheduler.text' },
]
</script>

<template>
  <section aria-labelledby="features" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="features"
      :eyebrow="t('features.eyebrow')"
      :icon="Layers"
      :title="t('features.title')"
      :intro="t('features.intro')"
    />
    <ul class="mx-auto mt-14 grid max-w-6xl gap-6 sm:grid-cols-2 lg:grid-cols-3">
      <li v-for="feature in features" :key="feature.title" class="first:sm:col-span-2 first:lg:col-span-3">
        <UiCard class="h-full gap-4 shadow-none">
          <UiCardHeader class="gap-4">
            <span class="flex size-10 items-center justify-center rounded-md bg-muted text-primary">
              <component :is="feature.icon" class="size-5" aria-hidden="true" />
            </span>
            <UiCardTitle class="text-lg leading-snug">{{ t(feature.title) }}</UiCardTitle>
          </UiCardHeader>
          <UiCardContent class="text-muted-foreground">{{ t(feature.text) }}</UiCardContent>
        </UiCard>
      </li>
    </ul>
  </section>
</template>
