<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The mark of the product: a small rotor with three blades. It turns slowly next to a task
// or a session that runs, and stands still for a person who asks for less motion.
withDefaults(defineProps<{ turning?: boolean }>(), { turning: false })
</script>

<template>
  <svg
    viewBox="0 0 24 24"
    class="size-5 shrink-0 text-primary"
    :class="turning ? 'rotor-turning' : ''"
    fill="currentColor"
    aria-hidden="true"
    focusable="false"
  >
    <path d="M12 12 L10.6 3.2 Q12 1.8 13.4 3.2 Z" />
    <path d="M12 12 L10.6 3.2 Q12 1.8 13.4 3.2 Z" transform="rotate(120 12 12)" />
    <path d="M12 12 L10.6 3.2 Q12 1.8 13.4 3.2 Z" transform="rotate(240 12 12)" />
    <circle cx="12" cy="12" r="2" />
  </svg>
</template>
