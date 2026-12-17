<script setup lang="ts">
// Read-only detail of the selected task. Text of tasks and comments is
// untrusted: it renders as text, never as HTML.
const props = defineProps<{ taskId: string }>()

const { t } = useI18n()
const route = useRoute()
const format = useFormat()
const label = useEnumLabel()

const id = computed(() => props.taskId)
const taskQuery = useTaskQuery(id)
const comments = useCommentsQuery(id)

const closeTo = computed(() => ({ path: route.path, query: { ...route.query, task: undefined } }))

const task = computed(() => taskQuery.data.value)
const status = useViewState(taskQuery, () => (task.value ? 1 : 0))
const commentStatus = useViewState(comments.query, () => comments.items.value.length)

const pullRequest = computed(() => {
  const url = task.value?.pull_request_url
  return url && /^https:\/\//.test(url) ? url : null
})

// The heading takes the focus when the detail opens and when another task is selected.
const heading = ref<HTMLElement | null>(null)
watch(
  () => props.taskId,
  () => heading.value?.focus({ preventScroll: false }),
  { flush: 'post', immediate: false },
)
onMounted(() => heading.value?.focus())
</script>

<template>
  <aside class="flex flex-col gap-4 rounded-control border p-4" :aria-label="t('task.detail.label')">
    <div class="flex items-start justify-between gap-2">
      <h2 ref="heading" tabindex="-1" class="font-semibold outline-none">
        {{ task?.title ?? t('task.detail.title') }}
      </h2>
      <BaseLinkButton :to="closeTo" variant="ghost" size="icon">
        <Icon name="lucide:x" aria-hidden="true" />
        <span class="sr-only">{{ t('task.detail.close') }}</span>
      </BaseLinkButton>
    </div>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-2">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <BaseSkeleton class="h-6" />
      <BaseSkeleton class="h-24" />
    </div>
    <div v-else-if="status === 'error'" role="alert" class="flex flex-col items-start gap-3">
      <p class="text-sm text-destructive">{{ t('states.error.title') }}</p>
      <BaseButton @click="taskQuery.refetch()">{{ t('states.error.retry') }}</BaseButton>
    </div>
    <template v-else-if="task">
      <div class="flex flex-wrap items-center gap-2">
        <TaskStateBadge :state="task.state" />
        <span v-if="task.step_key" class="text-sm text-muted-foreground">{{ task.step_key }}</span>
        <span v-if="task.step_status" class="text-sm text-muted-foreground">
          {{ label('task.stepStatus', task.step_status) }}
        </span>
        <span class="text-sm text-muted-foreground">{{ format.dateTime(task.updated_at) }}</span>
      </div>
      <p v-if="task.attention_reason" class="text-sm text-destructive">
        {{ label('task.attention', task.attention_reason) }}
      </p>
      <p v-if="task.pending_request?.instruction" class="text-sm">{{ task.pending_request.instruction }}</p>
      <p class="text-sm break-words whitespace-pre-wrap">
        {{ task.description || t('task.detail.noDescription') }}
      </p>
      <a
        v-if="pullRequest"
        :href="pullRequest"
        target="_blank"
        rel="noopener noreferrer"
        class="text-sm text-accent underline"
      >
        {{ t('task.detail.pullRequest') }}
      </a>

      <h3 class="text-sm font-semibold">{{ t('task.comment.title') }}</h3>
      <div v-if="commentStatus === 'loading'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <BaseSkeleton class="h-10" />
        <BaseSkeleton class="h-10" />
      </div>
      <div v-else-if="commentStatus === 'error'" role="alert" class="flex flex-col items-start gap-3">
        <p class="text-sm text-destructive">{{ t('task.comment.error') }}</p>
        <BaseButton @click="comments.query.refetch()">{{ t('states.error.retry') }}</BaseButton>
      </div>
      <p v-else-if="commentStatus === 'empty'" class="text-sm text-muted-foreground">
        {{ t('task.comment.empty') }}
      </p>
      <template v-else>
        <p v-if="comments.query.error.value" role="alert" class="text-sm text-destructive">
          {{ t('task.comment.error') }}
        </p>
        <ul class="flex flex-col gap-3">
          <li v-for="comment in comments.items.value" :key="comment.id" class="border-t pt-3">
            <p class="text-xs text-muted-foreground">
              {{ label('task.comment.kind', comment.kind) }} · {{ format.relative(comment.created_at) }}
            </p>
            <p class="text-sm break-words whitespace-pre-wrap">{{ comment.body }}</p>
          </li>
        </ul>
        <LoadMore
          :visible="comments.query.hasNextPage.value"
          :loading="comments.query.isLoading.value"
          @more="comments.query.loadNextPage()"
        />
      </template>
    </template>
  </aside>
</template>
