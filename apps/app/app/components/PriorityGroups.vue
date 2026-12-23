<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, CircleAlert, Pencil, Plus, RefreshCw, Trash2 } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The ordered priority groups of the projects, on the page Projects. The number of a group is its
// place in the list.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const query = usePriorityGroupsQuery()
const groups = computed(() => query.data.value ?? [])

// The dialog adds a group, or renames the one in `renaming`.
const editing = ref(false)
const renaming = ref<Schemas['PriorityGroup'] | null>(null)
const name = ref('')
const error = ref<string | undefined>()
const failure = ref<string | null>(null)
const busy = ref(false)
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function openDialog(group: Schemas['PriorityGroup'] | null) {
  renaming.value = group
  name.value = group?.name ?? ''
  error.value = undefined
  failure.value = null
  editing.value = true
}

async function submit() {
  failure.value = null
  error.value = name.value.trim() ? undefined : 'errors.field.required'
  if (error.value) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    if (renaming.value) {
      await mutations.updatePriorityGroup.mutateAsync({
        id: renaming.value.id,
        changes: { name: name.value.trim() },
      })
      notify.success(t('priorityGroup.renamed'))
    } else {
      await mutations.createPriorityGroup.mutateAsync(name.value.trim())
      notify.success(t('priorityGroup.added'))
    }
    editing.value = false
  } catch (caught) {
    const result = describeFailure(caught)
    error.value = result.fields.name
    failure.value = failureText(caught, t)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}

async function move(group: Schemas['PriorityGroup'], direction: -1 | 1) {
  busy.value = true
  try {
    await mutations.updatePriorityGroup.mutateAsync({
      id: group.id,
      changes: { position: group.position + direction },
    })
    await query.refetch()
  } catch (caught) {
    notify.failure(caught)
  } finally {
    busy.value = false
  }
  // The focus stays on the button of the group, so that it can move on with the keyboard.
  await nextTick()
  const button = (way: number) =>
    document.getElementById(
      `priority-group-${group.id}-${way < 0 ? 'up' : 'down'}`,
    ) as HTMLButtonElement | null
  const same = button(direction)
  ;(same && !same.disabled ? same : button(-direction))?.focus()
}

const removing = ref<Schemas['PriorityGroup'] | null>(null)
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (value: boolean) => {
    if (!value) removing.value = null
  },
})
async function remove(group: Schemas['PriorityGroup']) {
  try {
    await mutations.deletePriorityGroup.mutateAsync(group.id)
    notify.success(t('priorityGroup.removed'))
  } catch (caught) {
    notify.failure(caught)
  }
}
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3" :aria-labelledby="'priority-groups-title'">
    <h2 id="priority-groups-title" class="font-semibold">{{ t('priorityGroup.title') }}</h2>
    <UiSkeleton v-if="query.status.value === 'pending'" class="h-16" />
    <UiAlert v-else-if="!query.data.value" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>
        <p>{{ t(describeFailure(query.error.value).messageKey) }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">
          <RefreshCw />
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <template v-else>
      <p class="text-sm text-muted-foreground">
        {{ groups.length === 0 ? t('priorityGroup.none') : t('priorityGroup.hint') }}
      </p>
      <ol v-if="groups.length > 0" class="flex flex-col gap-2">
        <li v-for="(group, index) in groups" :key="group.id">
          <UiItem variant="outline" size="sm">
            <span class="tabular-nums text-muted-foreground">{{ group.position }}</span>
            <UiItemContent class="min-w-0 basis-32">
              <UiItemTitle class="w-full min-w-0">
                <span class="min-w-0 wrap-anywhere">{{ group.name }}</span>
              </UiItemTitle>
              <UiItemDescription>
                {{ t('priorityGroup.projects', { count: group.project_count }, group.project_count) }}
              </UiItemDescription>
            </UiItemContent>
            <UiItemActions>
              <UiButton
                :id="`priority-group-${group.id}-up`"
                variant="ghost"
                size="icon"
                :disabled="busy || index === 0"
                :aria-label="t('priorityGroup.moveUp', { name: group.name })"
                @click="move(group, -1)"
              >
                <ArrowUp />
              </UiButton>
              <UiButton
                :id="`priority-group-${group.id}-down`"
                variant="ghost"
                size="icon"
                :disabled="busy || index === groups.length - 1"
                :aria-label="t('priorityGroup.moveDown', { name: group.name })"
                @click="move(group, 1)"
              >
                <ArrowDown />
              </UiButton>
              <UiButton
                variant="ghost"
                size="icon"
                :aria-label="t('priorityGroup.rename', { name: group.name })"
                @click="openDialog(group)"
              >
                <Pencil />
              </UiButton>
              <UiButton
                variant="ghost"
                size="icon"
                :aria-label="t('priorityGroup.remove', { name: group.name })"
                @click="removing = group"
              >
                <Trash2 />
              </UiButton>
            </UiItemActions>
          </UiItem>
        </li>
      </ol>
      <UiButton variant="outline" class="self-start" @click="openDialog(null)">
        <Plus />
        {{ t('priorityGroup.add') }}
      </UiButton>
    </template>

    <FormDialog
      ref="dialog"
      v-model:open="editing"
      :title="renaming ? t('priorityGroup.renameTitle') : t('priorityGroup.add')"
      :description="renaming ? t('priorityGroup.renameText') : t('priorityGroup.addText')"
      :submit-label="renaming ? t('priorityGroup.save') : t('priorityGroup.add')"
      :busy="busy"
      :failure="failure"
      @submit="submit"
    >
      <TextField v-model="name" :label="t('priorityGroup.name')" :error="error" :maxlength="100" required />
    </FormDialog>
    <ConfirmDialog
      v-model:open="removeOpen"
      :title="t('priorityGroup.removeTitle', { name: removing?.name ?? '' })"
      :description="t('priorityGroup.removeText')"
      :confirm-label="t('priorityGroup.removeConfirm')"
      :cancel-label="t('dialog.cancel')"
      @confirm="removing && remove(removing)"
    />
  </section>
</template>
