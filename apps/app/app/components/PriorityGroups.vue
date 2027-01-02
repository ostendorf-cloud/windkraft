<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, Pencil, Plus, Trash2 } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The ordered priority groups of the projects, on the page Projects. The number of a group is its
// place in the list.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const query = usePriorityGroupsQuery()
const groups = computed(() => query.data.value ?? [])
const status = useViewState(query, () => (query.data.value !== undefined ? 1 : 0))

// The dialog adds a group, or renames the one in `renaming`.
const editing = ref(false)
const renaming = ref<Schemas['PriorityGroup'] | null>(null)
const name = ref('')
const error = ref<string | undefined>()
const failure = ref<string | null>(null)
const busy = ref(false)
const dialog = ref<{ focusInvalid: () => void } | null>(null)

const removing = ref<Schemas['PriorityGroup'] | null>(null)
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (value: boolean) => {
    if (!value) removing.value = null
  },
})
const remember = useOpener(() => editing.value || removeOpen.value)
function askRemove(group: Schemas['PriorityGroup'], button: HTMLElement) {
  remember(button)
  removing.value = group
}

function openDialog(group: Schemas['PriorityGroup'] | null, button: HTMLElement) {
  remember(button)
  renaming.value = group
  name.value = group?.name ?? ''
  error.value = undefined
  failure.value = null
  editing.value = true
}

async function submit() {
  if (busy.value) return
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

const menuId = (group: Schemas['PriorityGroup']) => `priority-group-${group.id}-menu`

async function move(group: Schemas['PriorityGroup'], direction: -1 | 1) {
  if (busy.value) return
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
  // The focus stays on the menu button of the group, so that it can move on with the keyboard.
  await nextTick()
  document.getElementById(menuId(group))?.focus()
}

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
    <ViewState
      :status="status"
      :error="status === 'error' ? query.error.value : undefined"
      :count="1"
      @retry="query.refetch()"
    >
      <p v-if="groups.length > 0" class="text-sm text-muted-foreground">{{ t('priorityGroup.hint') }}</p>
      <ViewState :status="groups.length === 0 ? 'empty' : 'content'" :empty-text="t('priorityGroup.none')">
        <ol class="flex flex-col gap-2">
          <li v-for="(group, index) in groups" :key="group.id">
            <ListRow
              :title="group.name"
              :line="[t('priorityGroup.projects', { count: group.project_count }, group.project_count)]"
            >
              <template #media>
                <span class="tabular-nums text-muted-foreground">{{ group.position }}</span>
              </template>
              <template #menu>
                <RowMenu :id="menuId(group)" v-slot="{ choose }" :name="group.name">
                  <UiDropdownMenuItem :disabled="busy || index === 0" @select="choose(() => move(group, -1))">
                    <ArrowUp />
                    {{ t('priorityGroup.moveUp') }}
                  </UiDropdownMenuItem>
                  <UiDropdownMenuItem
                    :disabled="busy || index === groups.length - 1"
                    @select="choose(() => move(group, 1))"
                  >
                    <ArrowDown />
                    {{ t('priorityGroup.moveDown') }}
                  </UiDropdownMenuItem>
                  <UiDropdownMenuItem @select="choose((button) => openDialog(group, button))">
                    <Pencil />
                    {{ t('priorityGroup.rename') }}
                  </UiDropdownMenuItem>
                  <UiDropdownMenuItem
                    variant="destructive"
                    @select="choose((button) => askRemove(group, button))"
                  >
                    <Trash2 />
                    {{ t('priorityGroup.remove') }}
                  </UiDropdownMenuItem>
                </RowMenu>
              </template>
            </ListRow>
          </li>
        </ol>
      </ViewState>
      <UiButton
        variant="outline"
        class="self-start"
        @click="openDialog(null, $event.currentTarget as HTMLElement)"
      >
        <Plus />
        {{ t('priorityGroup.add') }}
      </UiButton>
    </ViewState>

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
