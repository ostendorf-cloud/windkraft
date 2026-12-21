<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One version of a concept: the text, the acceptance criteria, what is left out, the cost frame and
// the projects. All text is untrusted and shows as safe Markdown.
const props = defineProps<{ concept: Schemas['ConceptVersion'] }>()
const { t } = useI18n()
const format = useFormat()
const projects = useProjectListQuery(false)
const names = computed(() =>
  props.concept.project_ids.map(
    (id) => projects.items.value.find((project) => project.id === id)?.name ?? id,
  ),
)
const limit = computed(() => {
  const micros = props.concept.cost_frame.max_cost_micros
  return micros === undefined ? null : format.number(micros / 1_000_000)
})
</script>

<template>
  <div class="flex min-w-0 flex-col gap-5 break-words">
    <MarkdownText :source="concept.concept" />
    <section class="flex flex-col gap-2">
      <h3 class="font-semibold">{{ t('initiatives.concept.criteria') }}</h3>
      <ul v-if="concept.acceptance_criteria.length > 0" class="list-disc space-y-1 pl-5">
        <li v-for="(item, index) in concept.acceptance_criteria" :key="index">
          <MarkdownText :source="item" />
        </li>
      </ul>
      <p v-else class="text-muted-foreground">{{ t('initiatives.concept.none') }}</p>
    </section>
    <section class="flex flex-col gap-2">
      <h3 class="font-semibold">{{ t('initiatives.concept.outOfScope') }}</h3>
      <ul v-if="concept.out_of_scope.length > 0" class="list-disc space-y-1 pl-5">
        <li v-for="(item, index) in concept.out_of_scope" :key="index">
          <MarkdownText :source="item" />
        </li>
      </ul>
      <p v-else class="text-muted-foreground">{{ t('initiatives.concept.none') }}</p>
    </section>
    <section class="flex flex-col gap-2">
      <h3 class="font-semibold">{{ t('initiatives.concept.cost') }}</h3>
      <MarkdownText :source="concept.cost_frame.text" />
      <p v-if="limit !== null" class="text-sm text-muted-foreground">
        {{ t('initiatives.concept.costLimit', { amount: limit }) }}
      </p>
    </section>
    <section class="flex flex-col gap-2">
      <h3 class="font-semibold">{{ t('initiatives.concept.projects') }}</h3>
      <ul v-if="names.length > 0" class="flex flex-wrap gap-2">
        <li v-for="name in names" :key="name">
          <UiBadge variant="secondary">{{ name }}</UiBadge>
        </li>
      </ul>
      <p v-else class="text-muted-foreground">{{ t('initiatives.concept.none') }}</p>
    </section>
  </div>
</template>
