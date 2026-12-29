<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Scale } from '@lucide/vue'

// A pointer to the comparison in the documentation. The table lives there, with a source for every
// cell. The address comes from the settings of the running site, like every link to the docs.
const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="compare" class="section-edge section-dots px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="compare"
      :eyebrow="t('compare.eyebrow')"
      :icon="Scale"
      :title="t('compare.title')"
      :intro="t('compare.intro')"
    />
    <div
      v-for="url in links.comparison ? [links.comparison] : []"
      :key="url"
      :data-ss-any="url"
      class="mt-8 flex justify-center"
    >
      <UiButton as-child variant="outline" size="lg">
        <a :href="url">{{ t('compare.link') }}<ArrowRight aria-hidden="true" /></a>
      </UiButton>
    </div>
  </section>
</template>
