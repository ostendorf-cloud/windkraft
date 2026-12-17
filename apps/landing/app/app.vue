<script setup lang="ts">
// The select component of the library (the language switch) injects this style element when its
// list opens, and it has no nonce to give it. The file server allows an inline style by its hash,
// and it reads the hashes from the pages of the build. The same text in the head of every page
// puts the hash into the policy, so the element the component injects is allowed without
// `unsafe-inline`. The rule is the one the component wants to apply. It must stay byte for byte
// the text in reka-ui, `Select/SelectViewport.js`. `task check:image-run` fails when it drifts.
const selectViewportStyle =
  ' /* Hide scrollbars cross-browser and enable momentum scroll for touch devices */ ' +
  '[data-reka-select-viewport] { scrollbar-width:none; -ms-overflow-style: none; ' +
  '-webkit-overflow-scrolling: touch; } [data-reka-select-viewport]::-webkit-scrollbar { display: none; } '

useHead({ style: [{ innerHTML: selectViewportStyle }] })
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>
