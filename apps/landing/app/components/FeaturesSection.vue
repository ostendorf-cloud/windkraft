<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  Box,
  CircleDot,
  Inbox,
  Layers,
  ListOrdered,
  MessagesSquare,
  Rocket,
  SquareTerminal,
  Terminal,
  Users,
} from '@lucide/vue'

// What else windkraft does, beside the runners and the usage. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const features = [
  { icon: MessagesSquare, title: 'features.orchestrator.title', text: 'features.orchestrator.text' },
  { icon: ListOrdered, title: 'features.workflows.title', text: 'features.workflows.text' },
  { icon: Inbox, title: 'features.inbox.title', text: 'features.inbox.text' },
  { icon: Users, title: 'features.opinions.title', text: 'features.opinions.text' },
  { icon: Rocket, title: 'features.releases.title', text: 'features.releases.text' },
  { icon: CircleDot, title: 'features.incoming.title', text: 'features.incoming.text' },
  { icon: Box, title: 'features.box.title', text: 'features.box.text' },
  { icon: SquareTerminal, title: 'features.terminal.title', text: 'features.terminal.text' },
  { icon: Terminal, title: 'features.clients.title', text: 'features.clients.text' },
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
      <li v-for="feature in features" :key="feature.title">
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
