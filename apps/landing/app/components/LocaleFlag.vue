<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The flag of a locale as a small inline SVG, for decoration only. It never carries the name of the
// language: the text next to it or the label of the control does. The colours are tokens of the
// flags in assets/css/landing.css.
defineProps<{ code: string }>()
</script>

<template>
  <svg
    viewBox="0 0 20 15"
    class="h-3.5 w-[1.1625rem] shrink-0 rounded-[2px] ring-1 ring-border"
    aria-hidden="true"
    focusable="false"
  >
    <template v-if="code === 'de-DE'">
      <rect width="20" height="5" y="0" fill="var(--flag-black)" />
      <rect width="20" height="5" y="5" fill="var(--flag-red)" />
      <rect width="20" height="5" y="10" fill="var(--flag-gold)" />
    </template>
    <template v-else>
      <rect width="20" height="15" fill="var(--flag-white)" />
      <rect
        v-for="stripe in [0, 2, 4, 6]"
        :key="`s${stripe}`"
        width="20"
        :height="15 / 7"
        :y="(stripe * 15) / 7"
        fill="var(--flag-red)"
      />
      <rect width="9" :height="(15 * 4) / 7" fill="var(--flag-blue)" />
    </template>
  </svg>
</template>
