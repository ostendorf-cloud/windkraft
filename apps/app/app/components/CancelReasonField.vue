<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { cancelReasons, type Schemas } from '@windkraft/api-client'

// Why a task an agent filed is not needed. It is optional, Activity counts the answers.
defineProps<{ label: string }>()

const model = defineModel<Schemas['CancelReason'] | ''>({ required: true })
const { t } = useI18n()
const enumLabel = useEnumLabel()

const options = computed(() => [
  { value: '', label: t('task.cancelReasonNone') },
  ...cancelReasons.map((value) => ({ value, label: enumLabel('task.cancelReason', value) })),
])
const value = computed({
  get: () => model.value as string,
  set: (next: string) => (model.value = next as Schemas['CancelReason'] | ''),
})
</script>

<template>
  <SelectField v-model="value" :label="label" :options="options" />
</template>
