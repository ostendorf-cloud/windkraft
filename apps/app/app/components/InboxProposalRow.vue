<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Navigation } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'
import type { RouteLocationRaw } from 'vue-router'

// A proposal of the inbox without a task. It may be about a project or a runner, which only the entry
// of the log names.
const props = defineProps<{
  item: Schemas['InboxItem']
  to: RouteLocationRaw
  selected: boolean
  title: string
  line: (string | null | undefined)[]
}>()

const proposals = useOrchestratorLogQuery({ state: 'proposed' }, { all: true })
const about = computed(() => {
  const entry = proposals.items.value.find((item) => item.id === props.item.proposal?.id)
  const name = entry ? targetName(entry) : null
  // The project of the item is the same name.
  return name && name !== props.item.project_name ? [name, ...props.line] : props.line
})
</script>

<template>
  <ListRow :to="to" :selected="selected" :title="title" :line="about" clamp>
    <template #media>
      <Navigation class="size-4" aria-hidden="true" />
    </template>
    <template #badges>
      <ItemLevelBadge :level="item.level" />
    </template>
  </ListRow>
</template>
