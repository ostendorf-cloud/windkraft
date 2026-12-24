<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Lightbulb } from '@lucide/vue'

// From an idea to merged pull requests with the orchestrator switched on. The keys are written
// out, so the check for unused keys sees them.
const { t } = useI18n()
const steps = [
  { title: 'flow.idea.title', text: 'flow.idea.text' },
  { title: 'flow.ask.title', text: 'flow.ask.text' },
  { title: 'flow.approve.title', text: 'flow.approve.text' },
  { title: 'flow.build.title', text: 'flow.build.text' },
  { title: 'flow.merge.title', text: 'flow.merge.text' },
]
</script>

<template>
  <section aria-labelledby="flow" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="flow"
      :eyebrow="t('flow.eyebrow')"
      :icon="Lightbulb"
      :title="t('flow.title')"
      :intro="t('flow.intro')"
    />
    <ol class="mx-auto mt-12 flex max-w-3xl flex-col gap-8">
      <li v-for="(step, index) in steps" :key="step.title" class="flex gap-4">
        <span
          class="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted font-semibold text-primary tabular-nums"
          aria-hidden="true"
          >{{ index + 1 }}</span
        >
        <div>
          <h3 class="font-semibold">{{ t(step.title) }}</h3>
          <p class="mt-2 text-muted-foreground">{{ t(step.text) }}</p>
        </div>
      </li>
    </ol>
    <p class="mx-auto mt-10 max-w-3xl text-center text-sm text-muted-foreground">{{ t('flow.planned') }}</p>
  </section>
</template>
