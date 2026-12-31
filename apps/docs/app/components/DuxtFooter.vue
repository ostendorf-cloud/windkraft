<!-- SPDX-License-Identifier: Elastic-2.0 -->
<!-- Adapted from @kirchdev/duxt 0.29.0, app/components/DuxtFooter.vue.
MIT License

Copyright (c) 2026 Titus Kirch

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
-->
<script setup lang="ts">
import { footerVersion } from '../../../footer-version.ts'
import CustomAppVersion from '@ostendorf-cloud/ui/app/components/custom/CustomAppVersion.vue'

const duxt = useDuxtConfig()
const localeLink = useDuxtLink()
const { t, locale } = useI18n()
const labels = useAppConfig().versionLabels
const value = useRuntimeConfig().public.version
const version = computed(() =>
  footerVersion(value, (v) => `${labels[locale.value === 'de-DE' ? 'de-DE' : 'en-US']} ${v}`),
)
const consent = useDuxtConsent()

const attribution = useDuxtAttributionLink(duxt)

const sidebarFoot = inject(duxtSidebarFootKey, undefined)

const legal = computed(() => duxtLegalLinks(duxt.legal, duxt.footer?.legal, (key) => t(key)))
</script>

<template>
  <footer class="mx-auto mt-8 w-full max-w-(--duxt-container-width) px-4 lg:px-8">
    <div
      class="flex flex-col items-center gap-2 border-t py-5 text-center text-sm text-muted-foreground sm:flex-row sm:justify-between sm:gap-3 sm:text-start"
    >
      <div
        class="flex flex-col items-center gap-2 sm:flex-1 sm:basis-0 sm:flex-row sm:flex-wrap sm:gap-x-4 sm:gap-y-1"
      >
        <NuxtLink
          :to="localeLink('/')"
          :aria-label="duxt.logo?.alt || duxt.title"
          class="inline-flex items-center gap-2 font-medium text-foreground"
        >
          <DuxtBrand size="sm" />
        </NuxtLink>
        <span v-if="duxt.footer?.copyright">{{ duxt.footer.copyright }}</span>
      </div>

      <p
        v-if="duxt.poweredBy !== false && duxt.layerVersion"
        class="sm:flex-1 sm:basis-0 sm:text-center"
        :class="{ 'lg:hidden': sidebarFoot }"
      >
        <NuxtLink
          :to="attribution.to"
          :external="attribution.external"
          :target="attribution.external ? '_blank' : undefined"
          :rel="attribution.external ? 'noopener' : undefined"
          class="transition-colors hover:text-foreground"
          @click="attribution.onClick?.($event)"
        >
          {{ $t('duxt.footer.poweredBy') }}

          <span class="font-medium text-foreground">duxt</span>&nbsp;<span class="font-mono"
            >v{{ duxt.layerVersion }}</span
          >
        </NuxtLink>
      </p>

      <div
        class="flex min-w-0 max-w-full flex-wrap items-center justify-center gap-x-4 gap-y-1 sm:flex-1 sm:basis-0 sm:justify-end"
        :class="{ 'max-sm:hidden': !legal.length && !consent.connected.value && !version }"
      >
        <NuxtLink
          v-for="link in legal"
          :key="link.to"
          :to="localeLink(link.to)"
          :target="link.external ? '_blank' : undefined"
          :rel="link.external ? 'noopener' : undefined"
          class="transition-colors hover:text-foreground"
        >
          <DuxtBidi :text="link.label" />
        </NuxtLink>
        <CustomAppVersion :version="version" />
        <button
          v-if="consent.connected.value"
          type="button"
          class="cursor-pointer transition-colors hover:text-foreground"
          @click="consent.open()"
        >
          {{ $t('duxt.footer.consent') }}
        </button>
      </div>
    </div>
  </footer>
</template>
