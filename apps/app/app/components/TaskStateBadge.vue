<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ state: Schemas['TaskState'] }>()
const enumLabel = useEnumLabel()

const label = computed(() => enumLabel('task.state', props.state))
const tone = computed(() =>
  props.state === 'needs_attention' ? 'destructive' : props.state === 'active' ? 'accent' : 'neutral',
)
</script>

<template>
  <BaseBadge :tone="tone">{{ label }}</BaseBadge>
</template>
