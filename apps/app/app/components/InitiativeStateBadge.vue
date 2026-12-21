<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ state: Schemas['InitiativeState'] }>()
const label = useEnumLabel()
</script>

<template>
  <UiBadge :variant="props.state === 'failed' ? 'destructive' : 'outline'">
    {{ label('initiatives.state', props.state) }}
  </UiBadge>
</template>
