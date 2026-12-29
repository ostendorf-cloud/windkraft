<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Plus } from '@lucide/vue'

// The sources of issues: the GitHub repositories and Linear teams windkraft reads, and the rule that starts a
// task by itself. A source with items is switched off, not deleted.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const sources = useSourceListQuery()
const projects = useProjectListQuery(false)
const status = useViewState(sources.query, () => (sources.query.data.value ? 1 : 0))
const noKinds = computed(() => sources.availableKinds.value.length === 0)

const dialogOpen = ref(false)
const editing = ref<Schemas['Source'] | undefined>(undefined)
const removing = ref<Schemas['Source'] | null>(null)
const busy = ref(false)
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (value: boolean) => {
    if (!value) removing.value = null
  },
})

const projectNames = computed(() => new Map(projects.items.value.map((p) => [p.id, p.name])))

const remember = useOpener(() => dialogOpen.value || removeOpen.value)

function openCreate(event: MouseEvent) {
  remember(event.currentTarget as HTMLElement)
  editing.value = undefined
  dialogOpen.value = true
}

function askRemove(source: Schemas['Source'], button: HTMLElement) {
  remember(button)
  removing.value = source
}

function openEdit(source: Schemas['Source'], button: HTMLElement) {
  remember(button)
  editing.value = source
  dialogOpen.value = true
}

function target(source: Schemas['Source']): string {
  if (source.kind === 'github') return source.repository ?? ''
  return source.linear_project_id ? `${source.team_id} / ${source.linear_project_id}` : (source.team_id ?? '')
}

function rule(source: Schemas['Source']): string {
  const parts = []
  if (source.start_labels.length > 0)
    parts.push(t('source.rule.labels', { list: source.start_labels.join(', ') }))
  if (source.start_authors.length > 0)
    parts.push(t('source.rule.authors', { list: source.start_authors.join(', ') }))
  return parts.length > 0 ? parts.join(' · ') : t('source.rule.waits')
}

async function toggle(source: Schemas['Source']) {
  try {
    await mutations.updateSource.mutateAsync({ id: source.id, changes: { enabled: !source.enabled } })
    notify.success(source.enabled ? t('source.disabled') : t('source.enabledDone'))
  } catch (error) {
    // A refusal names a field of the source, for example a place the person cannot read. There is no form
    // here, so the toast says what the field would.
    const [field] = Object.values(describeFailure(error).fields)
    if (field) notify.error(t(field))
    else notify.failure(error)
  }
}

async function remove() {
  const source = removing.value
  if (!source) return
  busy.value = true
  try {
    await mutations.deleteSource.mutateAsync(source.id)
    notify.success(t('source.removed'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader class="pr-16">
      <h2 class="leading-none font-semibold">{{ t('source.title') }}</h2>
      <UiCardDescription>{{ t('source.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <ViewState
        :status="status"
        :error="sources.query.error.value"
        shape="rows"
        @retry="sources.query.refetch()"
      >
        <ViewState
          :status="noKinds || sources.items.value.length === 0 ? 'empty' : 'content'"
          :empty-text="t(noKinds ? 'source.noKinds' : 'source.empty')"
        >
          <ul :aria-label="t('source.list')" class="flex flex-col gap-2">
            <li v-for="item in sources.items.value" :key="item.id" class="min-w-0">
              <ListRow
                :title="item.name"
                :line="[
                  `${t(`source.kind.${item.kind}`)} ${target(item)}`,
                  `${t('source.field.project')}: ${projectNames.get(item.project_id) ?? item.project_id}`,
                  `${t('source.rule.title')}: ${rule(item)}`,
                ]"
              >
                <template v-if="!item.enabled" #badges>
                  <UiBadge variant="outline">{{ t('source.off') }}</UiBadge>
                </template>
                <template #action>
                  <UiButton
                    variant="outline"
                    size="sm"
                    :aria-label="t('source.editLabel', { name: item.name })"
                    @click="openEdit(item, $event.currentTarget as HTMLElement)"
                  >
                    {{ t('source.edit.open') }}
                  </UiButton>
                </template>
                <template #menu>
                  <RowMenu v-slot="{ choose }" :name="item.name">
                    <UiDropdownMenuItem @select="toggle(item)">
                      {{ item.enabled ? t('source.switchOff') : t('source.switchOn') }}
                    </UiDropdownMenuItem>
                    <UiDropdownMenuItem
                      variant="destructive"
                      @select="choose((button) => askRemove(item, button))"
                    >
                      {{ t('source.remove') }}
                    </UiDropdownMenuItem>
                  </RowMenu>
                </template>
              </ListRow>
            </li>
          </ul>
        </ViewState>
        <div v-if="sources.availableKinds.value.length > 0">
          <UiButton @click="openCreate">
            <Plus />
            {{ t('source.new') }}
          </UiButton>
        </div>
      </ViewState>
    </UiCardContent>
    <SourceDialog v-model:open="dialogOpen" :source="editing" :kinds="sources.availableKinds.value" />
    <ConfirmDialog
      v-model:open="removeOpen"
      :title="t('source.removeTitle', { name: removing?.name ?? '' })"
      :description="t('source.removeText')"
      :confirm-label="t('source.remove')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="remove"
    />
  </UiCard>
</template>
