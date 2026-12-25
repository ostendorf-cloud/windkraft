<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { X } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The tasks a task waits for: a search over the open tasks of all projects and the list of the
// chosen ones. Titles are untrusted text and show as text.
const props = defineProps<{
  id: string
  /** The task that is edited: it cannot wait for itself. */
  taskId?: string
  error?: string
  /** Another label and hint, and fewer tasks, for another use of the same search. */
  label?: string
  hint?: string
  max?: number
}>()

const picks = defineModel<TaskPick[]>({ required: true })
const { t } = useI18n()

const search = ref('')
const open = ref(false)
// The search asks when the typing pauses, not on every key press.
const term = ref('')
let pause: ReturnType<typeof setTimeout> | undefined
watch(search, (text) => {
  clearTimeout(pause)
  pause = setTimeout(() => (term.value = text), 250)
})
onScopeDispose(() => clearTimeout(pause))
const results = useTaskSearchQuery(term, open)
const projects = useProjectListQuery(false)
const projectName = (id: string) => projects.items.value.find((item) => item.id === id)?.name

const options = computed(() =>
  (results.data.value ?? []).filter(
    (task) => task.id !== props.taskId && !picks.value.some((pick) => pick.id === task.id),
  ),
)
const full = computed(() => picks.value.length >= (props.max ?? dependencyMax))

function add(task: Schemas['TaskSummary'] | null) {
  if (!task || full.value) return
  picks.value = [...picks.value, { id: task.id, number: task.number, title: task.title }]
  search.value = ''
  open.value = false
}
const remove = (id: string) => (picks.value = picks.value.filter((pick) => pick.id !== id))
</script>

<template>
  <UiField :data-invalid="!!error">
    <UiFieldLabel :for="id">{{ label ?? t('dependencies.field.label') }}</UiFieldLabel>
    <ul v-if="picks.length" class="flex flex-col gap-1" :aria-label="t('dependencies.field.chosen')">
      <li v-for="pick in picks" :key="pick.id" class="flex min-w-0 items-start gap-2 text-sm">
        <span class="min-w-0 flex-1 pt-1.5 wrap-anywhere">
          <span class="tabular-nums text-muted-foreground">#{{ pick.number }}</span> {{ pick.title }}
        </span>
        <UiButton
          type="button"
          variant="ghost"
          size="icon-sm"
          :aria-label="t('dependencies.remove', { number: pick.number })"
          @click="remove(pick.id)"
        >
          <X />
        </UiButton>
      </li>
    </ul>
    <UiCombobox
      v-model:open="open"
      :model-value="null"
      :disabled="full"
      ignore-filter
      open-on-click
      @update:model-value="add($event as Schemas['TaskSummary'] | null)"
    >
      <UiComboboxAnchor class="w-full rounded-md border [&_[data-slot=command-input-wrapper]]:border-b-0">
        <UiComboboxInput
          :id="id"
          v-model="search"
          :placeholder="t('dependencies.field.search')"
          autocomplete="off"
          :aria-invalid="!!error"
          :aria-describedby="`${id}-hint`"
          @input="open = true"
        />
      </UiComboboxAnchor>
      <!-- After a failed search without an older result the list would be an empty box over the alert. -->
      <UiComboboxList
        v-if="!results.error.value || results.isLoading.value || options.length"
        class="w-(--reka-combobox-trigger-width)"
      >
        <UiComboboxViewport class="max-h-60 overflow-y-auto p-1">
          <p v-if="results.isLoading.value" role="status" class="px-2 py-3 text-sm text-muted-foreground">
            {{ t('states.loading') }}
          </p>
          <p
            v-else-if="!results.error.value && !options.length"
            class="px-2 py-3 text-sm text-muted-foreground"
          >
            {{ t('dependencies.field.none') }}
          </p>
          <UiComboboxItem v-for="task in options" :key="task.id" :value="task">
            <span class="flex min-w-0 flex-col">
              <span class="min-w-0 wrap-anywhere">#{{ task.number }} {{ task.title }}</span>
              <span class="text-xs text-muted-foreground">{{ projectName(task.project_id) }}</span>
            </span>
          </UiComboboxItem>
        </UiComboboxViewport>
      </UiComboboxList>
    </UiCombobox>
    <LoadError v-if="results.error.value" :error="results.error.value" @retry="results.refetch()" />
    <UiFieldDescription :id="`${id}-hint`">{{ hint ?? t('dependencies.field.hint') }}</UiFieldDescription>
    <UiFieldError :errors="[error]" />
  </UiField>
</template>
