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

function openCreate() {
  editing.value = undefined
  dialogOpen.value = true
}

function openEdit(source: Schemas['Source']) {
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
    notify.failure(error)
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
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('source.title') }}</h2>
      <UiCardDescription>{{ t('source.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <div v-if="sources.query.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-16" />
      </div>
      <UiAlert v-else-if="sources.query.status.value === 'error'" variant="destructive" role="alert">
        <UiAlertDescription>
          <p>{{ t(describeFailure(sources.query.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="sources.query.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <template v-else>
        <p v-if="sources.availableKinds.value.length === 0" class="text-sm text-muted-foreground">
          {{ t('source.noKinds') }}
        </p>
        <p v-else-if="sources.items.value.length === 0" class="text-sm text-muted-foreground">
          {{ t('source.empty') }}
        </p>
        <ul v-else :aria-label="t('source.list')" class="flex flex-col divide-y">
          <li
            v-for="item in sources.items.value"
            :key="item.id"
            class="flex flex-wrap items-center justify-between gap-3 py-3"
          >
            <div class="min-w-0">
              <p class="truncate font-medium">
                {{ item.name }}
                <UiBadge v-if="!item.enabled" variant="outline" class="ml-2">{{ t('source.off') }}</UiBadge>
              </p>
              <dl class="mt-1 grid grid-cols-[auto_1fr] gap-x-3 text-sm text-muted-foreground">
                <dt>{{ t(`source.kind.${item.kind}`) }}</dt>
                <dd class="font-mono break-all">{{ target(item) }}</dd>
                <dt>{{ t('source.field.project') }}</dt>
                <dd>{{ projectNames.get(item.project_id) ?? item.project_id }}</dd>
                <dt>{{ t('source.rule.title') }}</dt>
                <dd class="break-words">{{ rule(item) }}</dd>
              </dl>
            </div>
            <div class="flex flex-wrap gap-2">
              <UiButton
                variant="outline"
                size="sm"
                :aria-label="t('source.editLabel', { name: item.name })"
                @click="openEdit(item)"
              >
                {{ t('source.edit.open') }}
              </UiButton>
              <UiButton
                variant="outline"
                size="sm"
                :aria-label="t('source.toggleLabel', { name: item.name })"
                @click="toggle(item)"
              >
                {{ item.enabled ? t('source.switchOff') : t('source.switchOn') }}
              </UiButton>
              <UiButton
                variant="outline"
                size="sm"
                :aria-label="t('source.removeLabel', { name: item.name })"
                @click="removing = item"
              >
                {{ t('source.remove') }}
              </UiButton>
            </div>
          </li>
        </ul>
        <div v-if="sources.availableKinds.value.length > 0">
          <UiButton @click="openCreate">
            <Plus />
            {{ t('source.new') }}
          </UiButton>
        </div>
      </template>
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
