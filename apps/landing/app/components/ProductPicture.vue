<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shotHeight, shotWidth, type View } from '../../shared/shots'

// A screenshot of the web app in a window, once light and once dark. The class on the html element
// decides which one shows. Both load lazily, so the hidden one is not loaded. Width and height are
// set, so the page does not move when a picture arrives.
// `half` is for a picture that stands next to another from the width lg, so the browser takes the
// file that fits half the page.
const props = defineProps<{ view: View; title: string; alt: string; half?: boolean }>()
const shots = useShots(props.view)
const sizes = props.half
  ? '(min-width: 1200px) 562px, (min-width: 1024px) calc(50vw - 2.375rem), calc(100vw - 2rem)'
  : '(min-width: 1152px) 1086px, calc(100vw - 2rem)'
</script>

<template>
  <WindowFrame :title="title">
    <img
      class="shot-light block h-auto w-full"
      :src="shots.light.src"
      :srcset="shots.light.srcset"
      :sizes="sizes"
      :width="shotWidth"
      :height="shotHeight"
      :alt="alt"
      loading="lazy"
      decoding="async"
    />
    <img
      class="shot-dark h-auto w-full"
      :src="shots.dark.src"
      :srcset="shots.dark.srcset"
      :sizes="sizes"
      :width="shotWidth"
      :height="shotHeight"
      :alt="alt"
      loading="lazy"
      decoding="async"
    />
  </WindowFrame>
</template>
