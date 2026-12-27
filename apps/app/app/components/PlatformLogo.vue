<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { AppWindow } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What a runner runs on, as a small one-color logo with its name as text (see public/platforms/README.md).
const props = defineProps<{ platform: Schemas['RunnerPlatform'] }>()
const { t } = useI18n()
const base = useRuntimeConfig().app.baseURL
const name = computed(() => t(`runners.platform.${props.platform}`))

// WSL has a symbol: its owner allows no logo. The classes of the images follow the theme of the app.
const images = computed(() => {
  const file = (suffix: string) => `${base}platforms/${props.platform}${suffix}.svg`
  if (props.platform === 'kubernetes') {
    return [
      { src: file('-light'), class: 'dark:hidden' },
      { src: file('-dark'), class: 'hidden dark:block' },
    ]
  }
  return props.platform === 'linux' ? [{ src: file(''), class: 'dark:invert' }] : []
})
</script>

<template>
  <span
    role="img"
    :aria-label="name"
    :title="name"
    :data-platform="platform"
    class="inline-flex size-5 shrink-0"
  >
    <img
      v-for="image in images"
      :key="image.src"
      :src="image.src"
      alt=""
      class="size-full object-contain"
      :class="image.class"
    />
    <AppWindow v-if="platform === 'wsl'" aria-hidden="true" class="size-full" />
  </span>
</template>
