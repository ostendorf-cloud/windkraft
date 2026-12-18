<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Code } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section class="px-4 pt-16 pb-16 sm:px-6 sm:pt-24 sm:pb-24">
    <div class="mx-auto max-w-3xl text-center">
      <h1 class="text-4xl font-semibold tracking-tighter text-balance sm:text-6xl">{{ t('hero.title') }}</h1>
      <p class="mx-auto mt-6 max-w-2xl text-lg text-muted-foreground text-pretty sm:text-xl">
        {{ t('hero.lead') }}
      </p>
      <div class="mt-10 flex flex-wrap items-center justify-center gap-3">
        <UiButton v-if="links.start" as-child size="lg">
          <a :href="links.start">{{ t('hero.start') }}<ArrowRight aria-hidden="true" /></a>
        </UiButton>
        <UiButton v-if="links.repository" as-child size="lg" variant="outline">
          <a :href="links.repository"><Code aria-hidden="true" />{{ t('hero.source') }}</a>
        </UiButton>
      </div>
      <p class="mt-6 text-sm text-muted-foreground">{{ t('hero.note') }}</p>
    </div>
    <div class="mx-auto mt-14 max-w-6xl sm:mt-20">
      <ProductPicture />
    </div>
  </section>
</template>
