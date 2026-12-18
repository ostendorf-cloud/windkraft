<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Boxes, FileText, Server, Ship, ShieldAlert } from '@lucide/vue'

// How to run it, the license, and the security model in two sentences. The command is the one of
// the guide to the Helm chart in the documentation.
const { t } = useI18n()
const links = useSiteLinks()
const items = [
  { icon: Ship, title: 'self.helm.title', text: 'self.helm.text' },
  { icon: Boxes, title: 'self.compose.title', text: 'self.compose.text' },
  { icon: FileText, title: 'self.license.title', text: 'self.license.text' },
]
const command =
  'helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \\\n' +
  '  --version <version> --namespace windkraft --values values.yaml'
</script>

<template>
  <section aria-labelledby="self" class="border-t px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto grid max-w-6xl items-center gap-12 lg:grid-cols-2 lg:gap-16">
      <div>
        <SectionHeading
          id="self"
          align="start"
          :eyebrow="t('self.eyebrow')"
          :icon="Server"
          :title="t('self.title')"
          :intro="t('self.intro')"
        />
        <ul class="mt-8 flex flex-col gap-5">
          <li v-for="item in items" :key="item.title" class="flex gap-3">
            <component :is="item.icon" class="mt-0.5 size-5 shrink-0 text-primary" aria-hidden="true" />
            <div>
              <h3 class="leading-snug font-semibold">{{ t(item.title) }}</h3>
              <p class="mt-1 text-muted-foreground">{{ t(item.text) }}</p>
            </div>
          </li>
        </ul>
      </div>
      <WindowFrame :title="t('self.terminalTitle')">
        <pre
          class="p-4 font-mono text-sm leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] sm:p-6"
        ><span class="select-none text-muted-foreground">$ </span>{{ command }}</pre>
      </WindowFrame>
    </div>
    <div
      class="mx-auto mt-12 flex max-w-6xl flex-col gap-4 rounded-xl border bg-muted/40 p-6 sm:flex-row sm:items-start sm:gap-6 sm:p-8"
    >
      <ShieldAlert class="size-6 shrink-0 text-primary" aria-hidden="true" />
      <div class="flex flex-col gap-3">
        <h3 class="text-lg leading-snug font-semibold">{{ t('self.security.title') }}</h3>
        <p class="max-w-3xl text-muted-foreground">{{ t('self.security.text') }}</p>
        <div v-if="links.security" :data-wk-any="links.security">
          <UiButton as-child variant="outline" size="sm">
            <a :href="links.security">{{ t('self.security.link') }}<ArrowRight aria-hidden="true" /></a>
          </UiButton>
        </div>
      </div>
    </div>
  </section>
</template>
