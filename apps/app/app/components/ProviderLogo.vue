<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The logo of a provider, the unchanged file of its vendor (see public/providers/README.md). With `showName`
// the name stands beside it as text. Without it, the logo carries the name as its text. `--logo-size` sets
// another size than 20 px.
const props = withDefaults(defineProps<{ provider: Schemas['AgentType']; showName?: boolean }>(), {
  showName: false,
})
const { t } = useI18n()
const base = useRuntimeConfig().app.baseURL
const name = computed(() => t(`providers.name.${props.provider}`))

// Some vendors publish one file for each theme. The classes follow the theme of the app.
const images = computed(() => {
  const file = (suffix: string) => `${base}providers/${props.provider}${suffix}.svg`
  if (props.provider === 'codex' || props.provider === 'opencode') {
    return [
      { src: file('-light'), class: 'dark:hidden' },
      { src: file('-dark'), class: 'hidden dark:block' },
    ]
  }
  return [{ src: file(''), class: '' }]
})
</script>

<template>
  <span class="inline-flex items-center gap-2">
    <span class="inline-flex size-(--logo-size,1.25rem) shrink-0" :data-provider="provider">
      <img
        v-for="image in images"
        :key="image.src"
        :src="image.src"
        :alt="showName ? '' : name"
        class="size-full object-contain"
        :class="image.class"
      />
    </span>
    <span v-if="showName">{{ name }}</span>
  </span>
</template>
