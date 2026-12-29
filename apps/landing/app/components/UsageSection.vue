<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, ChartColumn } from '@lucide/vue'

// What the agents use, what is left of the limits and what holds the work up. The note on the cost
// stays right below the picture that shows one. The keys are written out, so the check for unused
// keys sees them.
const { t } = useI18n()
const links = useSiteLinks()
const parts = [
  { view: 'limits', title: 'usage.limitsTitle', text: 'usage.limitsText', alt: 'usage.limitsAlt' },
  { view: 'hold-ups', title: 'usage.holdUpsTitle', text: 'usage.holdUpsText', alt: 'usage.holdUpsAlt' },
] as const
</script>

<template>
  <section aria-labelledby="usage" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="usage"
      :eyebrow="t('usage.eyebrow')"
      :icon="ChartColumn"
      :title="t('usage.title')"
      :intro="t('usage.intro')"
    />
    <div class="mx-auto mt-12 max-w-6xl">
      <ProductPicture view="usage" :title="t('usage.windowTitle')" :alt="t('usage.pictureAlt')" />
    </div>
    <div class="mx-auto mt-8 max-w-3xl">
      <h3 class="font-semibold">{{ t('usage.costTitle') }}</h3>
      <p class="mt-2 text-muted-foreground">{{ t('usage.costText') }}</p>
      <p class="mt-2 text-muted-foreground">{{ t('usage.attribution') }}</p>
    </div>
    <div class="mx-auto mt-14 grid max-w-6xl gap-10 lg:grid-cols-2 lg:gap-6">
      <div v-for="part in parts" :key="part.view" class="flex min-w-0 flex-col gap-4">
        <div>
          <h3 class="font-semibold">{{ t(part.title) }}</h3>
          <p class="mt-2 text-muted-foreground">{{ t(part.text) }}</p>
        </div>
        <ProductPicture class="mt-auto" half :view="part.view" :title="t(part.title)" :alt="t(part.alt)" />
      </div>
    </div>
    <p class="mx-auto mt-12 max-w-3xl text-center text-muted-foreground">{{ t('usage.reviewText') }}</p>
    <div
      v-for="url in links.usage ? [links.usage] : []"
      :key="url"
      :data-ss-any="url"
      class="mt-8 flex justify-center"
    >
      <UiButton as-child variant="outline">
        <a :href="url">{{ t('usage.link') }}<ArrowRight aria-hidden="true" /></a>
      </UiButton>
    </div>
  </section>
</template>
