<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Holds a waiting item or a task in the backlog: why, and optionally until which task is done.
const props = defineProps<{ task: Schemas['Task'] }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const reason = ref('')
const picks = ref<TaskPick[]>([])
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const busy = ref(false)
const open = computed({
  get: () => true,
  set: (value: boolean) => {
    if (!value) emit('close')
  },
})

async function submit() {
  if (busy.value) return
  failure.value = null
  errors.value = {}
  if (!reason.value.trim()) {
    errors.value = { reason: 'errors.field.required' }
    return
  }
  busy.value = true
  try {
    const until = picks.value[0]?.id
    await mutations.hold.mutateAsync({
      id: props.task.id,
      hold: { reason: reason.value.trim(), ...(until ? { until_task_id: until } : {}) },
    })
    notify.success(t('task.action.held'))
    emit('close')
  } catch (error) {
    // The input stays.
    const result = describeFailure(error)
    failure.value = failureText(error, t)
    errors.value = result.fields
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="t('task.hold.title', { number: task.number })"
    :description="t(task.state === 'backlog' ? 'task.hold.backlogDescription' : 'task.hold.description')"
    :submit-label="t('task.action.hold')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <TextAreaField
      v-model="reason"
      :label="t('task.hold.reason')"
      :error="errors.reason"
      :maxlength="500"
      :rows="3"
      count
      required
    />
    <DependencyField
      id="hold-until"
      v-model="picks"
      :task-id="task.id"
      :label="t('task.hold.until')"
      :hint="t('task.hold.untilHint')"
      :max="1"
      :error="errors.until_task_id ? t(errors.until_task_id) : undefined"
    />
  </FormDialog>
</template>
