<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ state: Schemas['TaskState'] }>()
const label = useEnumLabel()
</script>

<template>
  <UiBadge :variant="props.state === 'needs_attention' ? 'destructive' : 'outline'">
    {{ label('task.state', props.state) }}
  </UiBadge>
</template>
