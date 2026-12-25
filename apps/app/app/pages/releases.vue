<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'

// The releases. Without a project in the URL it lists the open and latest releases of all projects,
// with one the releases of that project, each with its progress. With a release it shows the groups
// of its tasks, and in a published release what needs a decision.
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

const projectId = computed(() => chosen.value)
const projectModel = computed({
  get: () => projectId.value ?? '',
  // A release belongs to a project, so both change in one step.
  set: (value: string) =>
    void router.replace({
      query: { ...route.query, project: value || undefined, release: undefined, task: undefined },
    }),
})

// An archived project is not in the list: a link to it asks for the project itself.
const listed = computed(() => projects.items.value.find((p) => p.id === projectId.value))
const unlisted = useProjectQuery(() =>
  listed.value || projects.query.status.value === 'pending' ? null : projectId.value,
)
const projectName = computed(() => listed.value?.name ?? unlisted.data.value?.name ?? projectId.value ?? '')
const projectOptions = computed(() => {
  const options = [
    { value: '', label: t('filters.all') },
    ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
  ]
  // The filter of the URL keeps its entry.
  if (projectId.value && !listed.value) options.push({ value: projectId.value, label: projectName.value })
  return options
})

// What is typed into the URL and is no release shows the list, and so does a release without its
// project.
const current = computed(() => (projectId.value && release.value ? parseRelease(release.value) : null))
const all = useAllReleasesQuery(() => projectId.value === null)
const list = useReleaseListQuery(projectId)
const detail = useReleaseQuery(projectId, current)
const allStatus = useViewState(all.query, () => all.items.value.length)
const listStatus = useViewState(list.query, () => list.items.value.length)
const detailStatus = useViewState(detail, () => (detail.data.value ? 1 : 0))

// The releases of the list, of all projects or of the chosen one.
const items = computed(() => {
  const id = projectId.value
  if (id === null) return all.items.value.map((item) => ({ ...item, project: item.project_id }))
  return list.items.value.map((item) => ({ ...item, project: id, project_name: null }))
})
const shown = computed(() => (projectId.value === null ? all.query : list.query))

const status = computed<ViewStatus>(() => {
  if (current.value) return detailStatus.value
  return projectId.value === null ? allStatus.value : listStatus.value
})
const error = computed(() => (current.value ? detail.error.value : shown.value.error.value))
function retry() {
  void projects.query.refetch()
  if (current.value) void detail.refetch()
  else void shown.value.refetch()
}

const title = (name: string) =>
  name === nextRelease ? t('releases.next') : t('releases.version', { version: name })
const linkTo = (name: string, project = projectId.value) => ({
  path: localePath('/releases'),
  query: { project: project ?? undefined, release: name },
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

const notify = useNotify()
const mutations = useTaskMutations()
const checking = ref(false)
async function checkTags() {
  if (!projectId.value || !current.value) return
  checking.value = true
  try {
    await mutations.checkRelease.mutateAsync({ projectId: projectId.value, version: current.value })
  } catch (error) {
    notify.failure(error)
  } finally {
    checking.value = false
  }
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
      :empty-title="
        projectId ? t('releases.emptyProject.title', { project: projectName }) : t('releases.empty.title')
      "
      :empty-text="projectId ? t('releases.emptyProject.text') : t('releases.empty.text')"
      @retry="retry"
    >
      <template #filters>
        <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
        <UiButton v-if="projectId" variant="outline" @click="publishing = true">
          {{ t('releases.publish.open') }}
        </UiButton>
      </template>
      <template #empty-action>
        <UiButton v-if="projectId" variant="outline" @click="projectModel = ''">
          {{ t('releases.emptyProject.action') }}
        </UiButton>
        <UiButton v-else as-child variant="outline">
          <NuxtLink
            v-if="projects.query.status.value === 'success' && projects.items.value.length === 0"
            :to="localePath('/projects')"
          >
            {{ t('board.empty.action') }}
          </NuxtLink>
          <NuxtLink v-else :to="localePath('/tasks')">{{ t('releases.empty.action') }}</NuxtLink>
        </UiButton>
      </template>

      <div v-if="!current" class="flex flex-col gap-3">
        <p v-if="!projectId" class="text-sm text-muted-foreground">{{ t('releases.overview') }}</p>
        <ul class="flex flex-col gap-3">
          <li v-for="item in items" :key="`${item.project} ${item.release}`">
            <UiCard class="gap-2 py-4">
              <UiCardHeader class="px-4">
                <h2 class="flex flex-wrap items-baseline justify-between gap-2 font-semibold">
                  <NuxtLink
                    :to="linkTo(item.release, item.project)"
                    class="min-w-0 wrap-anywhere text-primary underline underline-offset-4"
                  >
                    {{
                      item.project_name === null
                        ? title(item.release)
                        : t('releases.inProject', {
                            project: item.project_name,
                            release: title(item.release),
                          })
                    }}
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
      </div>

      <div v-else-if="detail.data.value" class="flex flex-col gap-6">
        <NuxtLink
          :to="localePath('/releases')"
          class="inline-flex min-h-6 items-center gap-1 self-start text-sm text-primary underline underline-offset-4"
        >
          <ArrowLeft class="size-3.5" aria-hidden="true" />
          {{ t('releases.all') }}
        </NuxtLink>
        <div v-if="detail.data.value.published_at" class="flex flex-col gap-1 text-sm">
          <p>{{ t('releases.publishedAt', { time: format.dateTime(detail.data.value.published_at) }) }}</p>
        </div>
        <ReleaseTagCheck
          v-if="detail.data.value.published_at"
          :check="detail.data.value.tag_check"
          :version="detail.data.value.release"
          :selected="selected"
          :busy="checking"
          @check="checkTags"
        />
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
