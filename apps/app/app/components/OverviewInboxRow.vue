<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One item of the inbox on the overview: what the person does, and since when it waits. A task and a proposal
// open in the panel. A caught secret is closed in the inbox, so its row leads there.
const props = defineProps<{ item: Schemas['InboxItem']; selected: boolean }>()

const { t } = useI18n()
const label = useEnumLabel()
const format = useFormat()
const route = useRoute()
const localePath = useLocalePath()
const now = useNow()

const task = computed(() => props.item.task)
// Only the task itself holds its questions.
const asks = computed(() => props.item.human_kind === 'answers')
const full = useTaskQuery(() => (asks.value ? (task.value?.id ?? null) : null))

const operation = computed(() => {
  const name = props.item.proposal?.operation ?? ''
  const key = operationKeys[name]
  return key ? t(key) : name
})
const title = computed(() => {
  const { secret } = props.item
  if (secret) return t(`inbox.secret.title.${secret.source}`, { name: secret.name, runner: secret.runner })
  return task.value?.title ?? operation.value
})
const action = computed(() => {
  const { item } = props
  if (item.secret) return t('overview.needsYou.closeSecret')
  if (item.kind === 'proposal') return t('inbox.proposal.title', { operation: operation.value })
  if (item.human_kind) {
    const questions = full.data.value?.pending_request?.questions?.length ?? null
    const found = requestAction(task.value?.step_key, item.human_kind, questions)
    return found.count === null ? t(found.key) : t(found.key, { count: found.count }, found.count)
  }
  const reason = task.value?.attention_reason
  return reason ? label('task.attention', reason) : label('inbox.reason', item.reason)
})
const to = computed(() => {
  if (props.item.secret) return localePath('/inbox')
  const proposal = props.item.kind === 'proposal'
  return {
    query: {
      ...route.query,
      details: undefined,
      task: proposal ? undefined : props.item.id,
      proposal: proposal ? props.item.id : undefined,
    },
  }
})
const waited = computed(() => {
  const seconds = secondsSince(props.item.waiting_since, now.value)
  return seconds === null ? '' : t('overview.since', { time: format.duration(seconds, { short: true }) })
})
</script>

<template>
  <OverviewTaskRow
    :id="item.id"
    :to="to"
    :title="title"
    :project="item.project_name"
    :icon="item.secret ? 'secret' : item.kind === 'proposal' && !item.project_name ? 'proposal' : undefined"
    :action="action"
    :line="item.project_name"
    :task-id="task?.id"
    :step-key="item.secret ? null : task?.step_key"
    :time="waited"
    :selected="selected"
  />
</template>
