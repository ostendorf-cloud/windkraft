<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Bot, CircleCheck, Hourglass, Lightbulb, Server, User } from '@lucide/vue'

// From an idea to merged pull requests with the orchestrator switched on, and the steps of the
// default workflow that each build task runs through, in the order of the documentation
// (getting-started, the default workflow). The two triage steps only run for tasks that an agent
// created, so the list leaves them out. The keys are written out, so the check for unused keys
// sees them.
const { t } = useI18n()
const steps = [
  { title: 'flow.idea.title', text: 'flow.idea.text' },
  { title: 'flow.ask.title', text: 'flow.ask.text' },
  { title: 'flow.approve.title', text: 'flow.approve.text' },
  { title: 'flow.build.title', text: 'flow.build.text' },
  { title: 'flow.merge.title', text: 'flow.merge.text' },
]
const workflowSteps = [
  { name: 'workflow.research', type: 'agent' },
  { name: 'workflow.answers', type: 'person' },
  { name: 'workflow.plan', type: 'agent' },
  { name: 'workflow.planApproval', type: 'person' },
  { name: 'workflow.ready', type: 'queue' },
  { name: 'workflow.implement', type: 'agent' },
  { name: 'workflow.review', type: 'agent' },
  { name: 'workflow.security', type: 'agent' },
  { name: 'workflow.openPr', type: 'runner' },
  { name: 'workflow.ci', type: 'check' },
  { name: 'workflow.merge', type: 'check' },
] as const
const icons = { runner: Server, agent: Bot, person: User, queue: Hourglass, check: CircleCheck }
const typeNames = {
  runner: 'workflow.typeRunner',
  agent: 'workflow.typeAgent',
  person: 'workflow.typePerson',
  queue: 'workflow.typeQueue',
  check: 'workflow.typeCheck',
} as const
const typeClasses = {
  runner: 'border-primary/40 bg-muted text-foreground',
  agent: 'border-primary/40 bg-primary/10 text-foreground',
  person: 'border-foreground/40 bg-background text-foreground',
  queue: 'border-dashed bg-muted/60 text-foreground',
  check: 'bg-muted text-foreground',
} as const
const kinds = ['agent', 'person', 'queue', 'check', 'runner'] as const
</script>

<template>
  <section aria-labelledby="flow" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="flow"
      :eyebrow="t('flow.eyebrow')"
      :icon="Lightbulb"
      :title="t('flow.title')"
      :intro="t('flow.intro')"
    />
    <ol class="mx-auto mt-12 flex max-w-3xl flex-col gap-8">
      <li v-for="(step, index) in steps" :key="step.title" class="flex gap-4">
        <span
          class="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted font-semibold text-primary tabular-nums"
          aria-hidden="true"
          >{{ index + 1 }}</span
        >
        <div>
          <h3 class="font-semibold">{{ t(step.title) }}</h3>
          <p class="mt-2 text-muted-foreground">{{ t(step.text) }}</p>
        </div>
      </li>
    </ol>
    <p class="mx-auto mt-10 max-w-3xl text-center text-sm text-muted-foreground">{{ t('flow.planned') }}</p>
    <h3 class="mx-auto mt-16 max-w-3xl text-center text-xl font-semibold tracking-tight">
      {{ t('flow.stepsTitle') }}
    </h3>
    <ol class="mx-auto mt-8 flex max-w-5xl flex-wrap justify-center gap-3">
      <li
        v-for="(step, index) in workflowSteps"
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
    <div class="mx-auto mt-12 grid max-w-3xl gap-8 sm:grid-cols-2">
      <div>
        <h4 class="font-semibold">{{ t('workflow.stopsTitle') }}</h4>
        <p class="mt-2 text-muted-foreground">{{ t('workflow.stopsText') }}</p>
      </div>
      <div>
        <h4 class="font-semibold">{{ t('workflow.mergeTitle') }}</h4>
        <p class="mt-2 text-muted-foreground">{{ t('workflow.mergeText') }}</p>
      </div>
    </div>
  </section>
</template>
