<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Scale } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
// Facts of the product that the documentation states. Not measurements.
const facts = [
  { value: '1', label: 'hero.factApproval' },
  { value: '0', label: 'hero.factLogins' },
]
</script>

<template>
  <section class="hero px-4 pt-14 pb-16 sm:px-6 sm:pt-20 sm:pb-24">
    <HeroBackdrop />
    <div class="mx-auto max-w-3xl text-center">
      <p
        class="mx-auto inline-flex items-center gap-2 rounded-full border bg-background/70 px-3 py-1 text-xs font-medium text-primary"
      >
        <span class="size-1.5 rounded-full bg-primary" aria-hidden="true" />
        {{ t('hero.badge') }}
      </p>
      <h1 class="mt-6 text-4xl font-semibold tracking-tighter text-balance sm:text-5xl lg:text-6xl">
        {{ t('hero.title') }}
      </h1>
      <p class="mx-auto mt-6 max-w-2xl text-lg text-muted-foreground text-pretty sm:text-xl">
        {{ t('hero.lead') }}
      </p>
      <div class="mt-8 flex flex-wrap items-center justify-center gap-3">
        <UiButton v-for="url in links.start ? [links.start] : []" :key="url" as-child size="lg">
          <a :href="url">{{ t('hero.start') }}<ArrowRight aria-hidden="true" /></a>
        </UiButton>
        <UiButton as-child size="lg" variant="outline" class="bg-background/70">
          <a href="#compare"><Scale aria-hidden="true" />{{ t('hero.compare') }}</a>
        </UiButton>
      </div>
      <div class="mt-8"><InstallSwitch /></div>
      <ul class="mt-10 flex flex-wrap items-start justify-center gap-x-12 gap-y-6">
        <li v-for="fact in facts" :key="fact.label" class="flex flex-col items-center gap-1">
          <span class="text-3xl font-semibold tracking-tight tabular-nums">{{ fact.value }}</span>
          <span class="text-sm text-muted-foreground">{{ t(fact.label) }}</span>
        </li>
      </ul>
      <p class="mt-8 text-sm text-muted-foreground">{{ t('hero.note') }}</p>
    </div>
    <div class="mx-auto mt-14 max-w-6xl sm:mt-16">
      <ProductPicture view="task" :title="t('hero.windowTitle')" :alt="t('hero.pictureAlt')" />
    </div>
  </section>
</template>
