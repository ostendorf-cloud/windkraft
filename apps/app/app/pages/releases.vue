<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'

// The releases of a project. Without a release in the URL it lists them with their progress; with
// one it shows the groups of its tasks, and in a published release what needs a decision.
const { t } = useI18n()
const format = useFormat()
const route = useRoute()
const router = useRouter()
const localePath = useLocalePath()
useHead({ title: () => t('nav.releases') })

const projects = useProjectListQuery(false)
const chosen = useQueryParam('project')
const release = useQueryParam('release')
const selected = useQueryParam('task')

// Without a project in the URL the page shows the first project.
const projectId = computed(() => chosen.value ?? projects.items.value[0]?.id ?? null)
const projectModel = computed({
  get: () => projectId.value ?? '',
  // A release belongs to a project, so both change in one step.
  set: (value: string) =>
    void router.replace({
      query: { ...route.query, project: value || undefined, release: undefined, task: undefined },
    }),
})
const projectOptions = computed(() => projects.items.value.map((p) => ({ value: p.id, label: p.name })))

// What is typed into the URL and is no release shows the list.
const current = computed(() => (release.value ? parseRelease(release.value) : null))
const list = useReleaseListQuery(projectId)
const detail = useReleaseQuery(projectId, current)
const projectStatus = useViewState(projects.query, () => projects.items.value.length)
const listStatus = useViewState(list.query, () => list.items.value.length)
const detailStatus = useViewState(detail, () => (detail.data.value ? 1 : 0))

const status = computed<ViewStatus>(() => {
  if (projectStatus.value !== 'content') return projectStatus.value
  return current.value ? detailStatus.value : listStatus.value
})
const error = computed(
  () => projects.query.error.value ?? (current.value ? detail.error.value : list.query.error.value),
)
function retry() {
  void projects.query.refetch()
  if (current.value) void detail.refetch()
  else void list.query.refetch()
}

const title = (name: string) =>
  name === nextRelease ? t('releases.next') : t('releases.version', { version: name })
const linkTo = (name: string | null) => ({
  path: localePath('/releases'),
  query: { project: projectId.value ?? undefined, release: name ?? undefined },
})
const tasksLink = computed(() => ({
  path: localePath('/tasks'),
  query: { project: projectId.value ?? undefined, release: current.value ?? undefined },
}))

const published = computed(() => !!detail.data.value?.published_at)
const versions = computed(() => versionsOf(list.items.value))

// An empty group of a published release, and "late" of an open one, are not shown.
const groups = computed(() => {
  const data = detail.data.value
  if (!data) return []
  return releaseGroups
    .filter((group) => data.counts[group] > 0)
    .map((group) => ({ group, tasks: data.groups[group], count: data.counts[group] }))
})
const decisions = computed(() => (published.value ? groups.value.filter((g) => g.group !== 'done') : []))
const rest = computed(() => (published.value ? groups.value.filter((g) => g.group === 'done') : groups.value))

const marked = ref<string[]>([])
watch([projectId, current], () => (marked.value = []))
// A task that left the decision cannot stay chosen.
const open = computed(() => new Set(decisions.value.flatMap((g) => g.tasks.map((task) => task.id))))
const picked = computed(() => marked.value.filter((id) => open.value.has(id)))
function mark(id: string, on: boolean) {
  marked.value = on
    ? [...picked.value, id].slice(0, maxReleaseTasks)
    : picked.value.filter((other) => other !== id)
}

const publishing = ref(false)
const publishVersion = computed(() =>
  current.value && current.value !== nextRelease && !published.value ? current.value : '',
)
</script>

<template>
  <SplitView :detail="selected !== null">
    <ViewFrame
      :title="current ? title(current) : t('nav.releases')"
      :status="status"
      :error="error"
      :empty-title="t('releases.empty.title')"
      :empty-text="t('releases.empty.text')"
      @retry="retry"
    >
      <template #filters>
        <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
        <UiButton v-if="projectId" variant="outline" @click="publishing = true">
          {{ t('releases.publish.open') }}
        </UiButton>
      </template>
      <template #empty-action>
        <UiButton as-child variant="outline">
          <NuxtLink v-if="projects.items.value.length === 0" :to="localePath('/projects')">
            {{ t('board.empty.action') }}
          </NuxtLink>
          <NuxtLink v-else :to="localePath('/tasks')">{{ t('releases.empty.action') }}</NuxtLink>
        </UiButton>
      </template>

      <ul v-if="!current" class="flex flex-col gap-3">
        <li v-for="item in list.items.value" :key="item.release">
          <UiCard class="gap-2 py-4">
            <UiCardHeader class="px-4">
              <h2 class="flex flex-wrap items-baseline justify-between gap-2 font-semibold">
                <NuxtLink :to="linkTo(item.release)" class="text-primary underline underline-offset-4">
                  {{ title(item.release) }}
                </NuxtLink>
                <span v-if="item.published_at" class="text-sm font-normal text-muted-foreground">
                  {{ t('releases.publishedAt', { time: format.dateTime(item.published_at) }) }}
                </span>
              </h2>
            </UiCardHeader>
            <UiCardContent class="px-4">
              <ReleaseProgress :counts="item.counts" />
            </UiCardContent>
          </UiCard>
        </li>
      </ul>

      <div v-else-if="detail.data.value" class="flex flex-col gap-6">
        <NuxtLink
          :to="linkTo(null)"
          class="inline-flex min-h-6 items-center gap-1 self-start text-sm text-primary underline underline-offset-4"
        >
          <ArrowLeft class="size-3.5" aria-hidden="true" />
          {{ t('releases.all') }}
        </NuxtLink>
        <div v-if="detail.data.value.published_at" class="flex flex-col gap-1 text-sm">
          <p>{{ t('releases.publishedAt', { time: format.dateTime(detail.data.value.published_at) }) }}</p>
          <p class="text-muted-foreground">{{ t('releases.note') }}</p>
        </div>
        <ReleaseProgress :counts="detail.data.value.counts" />
        <p v-if="groups.length === 0" class="text-muted-foreground">{{ t('releases.noTasks') }}</p>

        <section v-if="decisions.length > 0" class="flex flex-col gap-3">
          <h2 class="text-lg font-semibold">{{ t('releases.decide') }}</h2>
          <ReleaseBulkBar mode="decide" :task-ids="picked" :versions="versions" @done="marked = []" />
          <ReleaseTaskGroup
            v-for="g in decisions"
            :key="g.group"
            v-bind="g"
            level="h3"
            :selected="selected"
            :more="tasksLink"
            selectable
            :marked="picked"
            @mark="mark"
          />
        </section>
        <ReleaseTaskGroup
          v-for="g in rest"
          :key="g.group"
          v-bind="g"
          level="h2"
          :selected="selected"
          :more="tasksLink"
        />
      </div>

      <template #dialogs>
        <PublishReleaseDialog
          v-if="projectId"
          v-model:open="publishing"
          :project-id="projectId"
          :suggested="publishVersion"
          @published="(version) => router.push(linkTo(version))"
        />
      </template>
    </ViewFrame>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" variant="panel" />
    </template>
  </SplitView>
</template>
