<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { footerVersion } from '../../../footer-version.ts'

import { productName } from '../../shared/product'

const { t } = useI18n()
const config = useRuntimeConfig()
const version = computed(() =>
  footerVersion(config.public.version, (value) => t('footer.version', { value })),
)
const links = useSiteLinks()

const linkClass =
  'rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none'

// The imprint and the privacy policy are hosted by the operator. They show when the settings of
// the running image name them, and they are absent otherwise.
const legal = computed(() =>
  [
    { href: links.value.imprint, label: t('footer.imprint') },
    { href: links.value.privacy, label: t('footer.privacy') },
  ].filter((item): item is { href: string; label: string } => item.href !== null),
)
// The nav stays while one of its links is set. The file server reads this attribute.
const legalSettings = computed(() => legal.value.map((item) => item.href).join(' '))
</script>

<template>
  <footer class="border-t px-4 py-10 sm:px-6">
    <div class="mx-auto flex max-w-6xl flex-col gap-6 sm:flex-row sm:items-start sm:justify-between">
      <div class="flex flex-col gap-2">
        <span class="flex items-center gap-2 font-semibold">
          <RotorMark />
          {{ productName }}
        </span>
        <p class="text-sm text-muted-foreground">{{ t('footer.license') }}</p>
      </div>
      <div class="flex min-w-0 flex-col gap-3 sm:items-end">
        <nav :aria-label="t('footer.label')">
          <ul class="flex flex-wrap gap-x-6 gap-y-2 text-sm">
            <li v-for="url in links.docs ? [links.docs] : []" :key="url" :data-ss-any="url">
              <a :class="linkClass" :href="url">{{ t('footer.docs') }}</a>
            </li>
            <li v-for="url in links.security ? [links.security] : []" :key="url" :data-ss-any="url">
              <a :class="linkClass" :href="url">{{ t('footer.security') }}</a>
            </li>
            <li v-for="url in links.repository ? [links.repository] : []" :key="url" :data-ss-any="url">
              <a :class="linkClass" :href="url">{{ t('footer.github') }}</a>
            </li>
            <li v-for="url in links.license ? [links.license] : []" :key="url" :data-ss-any="url">
              <a :class="linkClass" :href="url">{{ t('footer.licenseLink') }}</a>
            </li>
          </ul>
        </nav>
        <div class="flex max-w-full flex-wrap gap-x-6 gap-y-2 text-sm empty:hidden sm:justify-end">
          <nav
            v-for="addresses in legalSettings ? [legalSettings] : []"
            :key="addresses"
            :data-ss-any="addresses"
            :aria-label="t('footer.legalLabel')"
          >
            <ul class="flex flex-wrap gap-x-6 gap-y-2 text-sm text-muted-foreground">
              <li v-for="item in legal" :key="item.href" :data-ss-any="item.href">
                <a :class="linkClass" :href="item.href" target="_blank" rel="noopener noreferrer"
                  >{{ item.label }}<span class="sr-only"> {{ t('footer.newTab') }}</span></a
                >
              </li>
            </ul>
          </nav>
          <CustomAppVersion :version="version" />
        </div>
      </div>
    </div>
  </footer>
</template>
