<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shotHeight, shotWidth } from '../../shared/shots'

// A screenshot of the web app in a window, once light and once dark. The class on the html element
// decides which one shows. Width and height are set, so the page does not move when it loads.
const { t } = useI18n()
const shots = useShots()
const sizes = '(min-width: 1152px) 1086px, calc(100vw - 2rem)'
</script>

<template>
  <WindowFrame :title="t('hero.windowTitle')">
    <img
      class="shot-light block h-auto w-full"
      :src="shots.light.src"
      :srcset="shots.light.srcset"
      :sizes="sizes"
      :width="shotWidth"
      :height="shotHeight"
      :alt="t('hero.pictureAlt')"
      decoding="async"
    />
    <img
      class="shot-dark h-auto w-full"
      :src="shots.dark.src"
      :srcset="shots.dark.srcset"
      :sizes="sizes"
      :width="shotWidth"
      :height="shotHeight"
      :alt="t('hero.pictureAlt')"
      decoding="async"
    />
  </WindowFrame>
</template>
