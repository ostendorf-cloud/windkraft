<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The mark of a project or of an account: two letters on a quiet tile. A project has the same color on
// every page, an account has the color and the letters of its program.
const props = withDefaults(
  defineProps<{ project?: string | null; provider?: Schemas['AgentType']; small?: boolean }>(),
  { project: undefined, provider: undefined, small: false },
)

const color = computed(() =>
  props.provider ? providerColor[props.provider] : projectColor(props.project ?? ''),
)
const letters = computed(() =>
  props.provider ? providerLetters[props.provider] : initialsOf(props.project ?? ''),
)
</script>

<template>
  <CustomMark
    :color-key="letters"
    :initials="letters"
    class="tinted-mark"
    :class="small ? 'size-7! rounded-md! text-[11px]!' : 'size-9! rounded-lg! text-[13px]!'"
    :style="{ '--mark-color': color }"
  />
</template>
