<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="cta" class="section-edge section-dots px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto max-w-3xl text-center">
      <h2 id="cta" class="text-3xl font-semibold tracking-tight text-balance sm:text-4xl">
        {{ t('cta.title') }}
      </h2>
      <p class="mx-auto mt-4 max-w-xl text-lg text-muted-foreground text-pretty">{{ t('cta.text') }}</p>
      <div class="mt-10 flex flex-wrap items-center justify-center gap-3">
        <UiButton v-for="url in links.start ? [links.start] : []" :key="url" as-child size="lg">
          <a :href="url">{{ t('hero.start') }}<ArrowRight aria-hidden="true" /></a>
        </UiButton>
        <UiButton
          v-for="url in links.repository ? [links.repository] : []"
          :key="url"
          as-child
          size="lg"
          variant="outline"
        >
          <a :href="url"><GithubMark />{{ t('hero.source') }}</a>
        </UiButton>
      </div>
      <p class="mt-6 text-sm text-muted-foreground">{{ t('hero.note') }}</p>
    </div>
  </section>
</template>
