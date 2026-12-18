<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Bot, CircleCheck, Hourglass, Route, User } from '@lucide/vue'

// The steps of the default workflow, in the order of the documentation (getting-started, the
// default workflow). The two triage steps only run for tasks that an agent created, so the
// list leaves them out and the text names them.
const { t } = useI18n()
const steps = [
  { name: 'workflow.research', type: 'agent' },
  { name: 'workflow.answers', type: 'person' },
  { name: 'workflow.plan', type: 'agent' },
  { name: 'workflow.planApproval', type: 'person' },
  { name: 'workflow.ready', type: 'queue' },
  { name: 'workflow.implement', type: 'agent' },
  { name: 'workflow.review', type: 'agent' },
  { name: 'workflow.security', type: 'agent' },
  { name: 'workflow.openPr', type: 'agent' },
  { name: 'workflow.ci', type: 'check' },
  { name: 'workflow.merge', type: 'check' },
] as const
const icons = { agent: Bot, person: User, queue: Hourglass, check: CircleCheck }
const typeNames = {
  agent: 'workflow.typeAgent',
  person: 'workflow.typePerson',
  queue: 'workflow.typeQueue',
  check: 'workflow.typeCheck',
} as const
const typeClasses = {
  agent: 'border-primary/40 bg-primary/10 text-foreground',
  person: 'border-foreground/40 bg-background text-foreground',
  queue: 'border-dashed bg-muted/60 text-foreground',
  check: 'bg-muted text-foreground',
} as const
const kinds = ['agent', 'person', 'queue', 'check'] as const
</script>

<template>
  <section aria-labelledby="workflow" class="section-edge section-dots px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="workflow"
      :eyebrow="t('workflow.eyebrow')"
      :icon="Route"
      :title="t('workflow.title')"
      :intro="t('workflow.intro')"
    />
    <ol class="mx-auto mt-12 flex max-w-5xl flex-wrap justify-center gap-3">
      <li
        v-for="(step, index) in steps"
        :key="step.name"
        class="flex items-center gap-2.5 rounded-lg border px-3.5 py-2.5 text-sm font-medium shadow-xs"
        :class="typeClasses[step.type]"
      >
        <span class="text-xs text-muted-foreground tabular-nums" aria-hidden="true">{{ index + 1 }}</span>
        <component :is="icons[step.type]" class="size-4 text-primary" aria-hidden="true" />
        <span>{{ t(step.name) }}</span>
        <span class="sr-only">({{ t(typeNames[step.type]) }})</span>
      </li>
    </ol>
    <ul
      class="mx-auto mt-6 flex max-w-5xl flex-wrap justify-center gap-x-6 gap-y-2 text-sm text-muted-foreground"
    >
      <li v-for="kind in kinds" :key="kind" class="flex items-center gap-2">
        <component :is="icons[kind]" class="size-4 text-primary" aria-hidden="true" />
        {{ t(typeNames[kind]) }}
      </li>
    </ul>
    <div class="mx-auto mt-12 grid max-w-5xl gap-8 sm:grid-cols-3">
      <div>
        <h3 class="font-semibold">{{ t('workflow.stopsTitle') }}</h3>
        <p class="mt-2 text-muted-foreground">{{ t('workflow.stopsText') }}</p>
      </div>
      <div>
        <h3 class="font-semibold">{{ t('workflow.mergeTitle') }}</h3>
        <p class="mt-2 text-muted-foreground">{{ t('workflow.mergeText') }}</p>
      </div>
      <div>
        <h3 class="font-semibold">{{ t('workflow.triageTitle') }}</h3>
        <p class="mt-2 text-muted-foreground">{{ t('workflow.triageText') }}</p>
      </div>
    </div>
  </section>
</template>
