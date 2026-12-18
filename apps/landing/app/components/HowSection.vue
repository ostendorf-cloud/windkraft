<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Route } from '@lucide/vue'

// The steps of the default workflow, from a task to a merged pull request.
const { t } = useI18n()
const steps = [
  { title: 'how.step1.title', text: 'how.step1.text' },
  { title: 'how.step2.title', text: 'how.step2.text' },
  { title: 'how.step3.title', text: 'how.step3.text' },
  { title: 'how.step4.title', text: 'how.step4.text' },
]
</script>

<template>
  <section aria-labelledby="how" class="border-t bg-muted/40 px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="how"
      :eyebrow="t('how.eyebrow')"
      :icon="Route"
      :title="t('how.title')"
      :intro="t('how.intro')"
    />
    <ol class="mx-auto mt-14 grid max-w-6xl gap-10 sm:grid-cols-2 lg:grid-cols-4 lg:gap-8">
      <li v-for="(step, index) in steps" :key="step.title" class="flex flex-col gap-3">
        <span
          class="flex size-9 items-center justify-center rounded-full border border-primary text-sm font-semibold text-primary tabular-nums"
          aria-hidden="true"
        >
          {{ index + 1 }}
        </span>
        <h3 class="text-lg leading-snug font-semibold">{{ t(step.title) }}</h3>
        <p class="text-muted-foreground">{{ t(step.text) }}</p>
      </li>
    </ol>
  </section>
</template>
