<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The label of the installation, as the operator wrote it. Nothing without one.
const instance = useInstanceQuery()
</script>

<template>
  <span
    v-if="instance.data.value?.label"
    data-testid="instance-badge"
    class="min-w-0 truncate rounded-md px-2 py-0.5 text-xs font-semibold"
    :class="instanceClass(instance.data.value.color)"
    :title="instance.data.value.label"
  >
    {{ instance.data.value.label }}
  </span>
</template>
