<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Server } from '@lucide/vue'

// One server with runners on several machines, each with its accounts and agent programs. The names
// of the programs are fixed names. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const links = useSiteLinks()
const places = [
  { title: 'runners.linux.title', text: 'runners.linux.text' },
  { title: 'runners.wsl.title', text: 'runners.wsl.text' },
  { title: 'runners.kubernetes.title', text: 'runners.kubernetes.text' },
]
const programs = [
  { name: 'Claude Code', text: 'runners.claude' },
  { name: 'Codex', text: 'runners.codex' },
  { name: 'Antigravity', text: 'runners.antigravity' },
  { name: 'OpenCode', text: 'runners.opencode' },
]
</script>

<template>
  <section aria-labelledby="runners" class="section-edge section-dots px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="runners"
      :eyebrow="t('runners.eyebrow')"
      :icon="Server"
      :title="t('runners.title')"
      :intro="t('runners.intro')"
    />
    <div class="mx-auto mt-12 max-w-6xl">
      <ProductPicture view="runners" :title="t('runners.windowTitle')" :alt="t('runners.pictureAlt')" />
    </div>
    <ul class="mx-auto mt-10 grid max-w-6xl gap-6 lg:grid-cols-3">
      <li v-for="place in places" :key="place.title">
        <UiCard class="h-full gap-3 shadow-none">
          <UiCardHeader>
            <h3 class="text-lg leading-snug font-semibold">{{ t(place.title) }}</h3>
          </UiCardHeader>
          <UiCardContent class="text-muted-foreground">{{ t(place.text) }}</UiCardContent>
        </UiCard>
      </li>
    </ul>
    <div class="mx-auto mt-12 max-w-3xl">
      <h3 class="font-semibold">{{ t('runners.accountsTitle') }}</h3>
      <p class="mt-2 text-muted-foreground">{{ t('runners.accountsText') }}</p>
      <h3 class="mt-10 font-semibold">{{ t('runners.programsTitle') }}</h3>
      <dl class="mt-4 flex flex-col gap-4">
        <div v-for="program in programs" :key="program.name">
          <dt class="font-medium">{{ program.name }}</dt>
          <dd class="mt-1 text-muted-foreground">{{ t(program.text) }}</dd>
        </div>
      </dl>
    </div>
    <div class="mt-10 flex flex-wrap justify-center gap-3">
      <div v-for="url in links.hosts ? [links.hosts] : []" :key="url" :data-ss-any="url">
        <UiButton as-child variant="outline">
          <a :href="url">{{ t('runners.hostLink') }}<ArrowRight aria-hidden="true" /></a>
        </UiButton>
      </div>
      <div v-for="url in links.programs ? [links.programs] : []" :key="url" :data-ss-any="url">
        <UiButton as-child variant="outline">
          <a :href="url">{{ t('runners.programsLink') }}<ArrowRight aria-hidden="true" /></a>
        </UiButton>
      </div>
    </div>
  </section>
</template>
