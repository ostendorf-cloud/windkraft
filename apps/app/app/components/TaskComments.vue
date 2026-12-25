<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The comments of a task with their kind, step and outcome, and a form for a new one.
// The text of a comment is untrusted Markdown: MarkdownText shows it safely.
const props = withDefaults(
  defineProps<{
    taskId: string
    level?: 'h2' | 'h3'
    /** A comment to move to. A new object moves to it again. */
    reveal?: { id: string } | null
  }>(),
  { level: 'h3', reveal: null },
)

const { t, te } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useTaskMutations()

const id = computed(() => props.taskId)
const comments = useCommentsQuery(id)
const status = useViewState(comments.query, () => comments.items.value.length)

// The list is read in pages, so the comment may be on one that is not there yet.
watch(
  () => props.reveal,
  async (wanted) => {
    if (!wanted) return
    const loaded = () => comments.items.value.some((comment) => comment.id === wanted.id)
    while (!loaded() && comments.query.hasNextPage.value && !comments.query.error.value) {
      await comments.query.loadNextPage()
    }
    await nextTick()
    const element = document.getElementById(`comment-${wanted.id}`)
    element?.scrollIntoView({ block: 'start' })
    element?.focus({ preventScroll: true })
  },
)

const body = ref('')
const fieldError = ref<string | null>(null)
const busy = ref(false)

/** The sentence of a system comment with a known code, and the detail of the server below it. */
function view(comment: (typeof comments.items.value)[number]) {
  return systemCommentView(comment, (key) => te(key), t('orchestrator.name'))
}

/** "Review: changes requested". Without a step only the kind shows. */
function heading(comment: (typeof comments.items.value)[number]): string {
  const kind = label('task.comment.kind', comment.kind)
  if (!comment.step_name) return kind
  return comment.outcome
    ? t('task.comment.stepOutcome', { step: comment.step_name, outcome: humanizeKey(comment.outcome) })
    : t('task.comment.stepOnly', { kind, step: comment.step_name })
}

async function submit() {
  fieldError.value = null
  if (body.value.trim() === '') {
    fieldError.value = t('errors.field.required')
    return
  }
  busy.value = true
  try {
    await mutations.comment.mutateAsync({ id: props.taskId, body: body.value.trim() })
    body.value = ''
    notify.success(t('task.comment.added'))
  } catch (error) {
    // The text stays in the field.
    const result = describeFailure(error)
    fieldError.value = result.fields.body ? t(result.fields.body) : failureText(error, t)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="flex flex-col gap-4" :aria-label="t('task.comment.title')">
    <component :is="level" class="text-sm font-semibold">{{ t('task.comment.title') }}</component>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-2">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-12" />
      <UiSkeleton class="h-12" />
    </div>
    <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
      <UiAlertDescription>
        <p>{{ t('task.comment.error') }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="comments.query.refetch()">
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <p v-else-if="status === 'empty'" class="text-sm text-muted-foreground">{{ t('task.comment.empty') }}</p>
    <template v-else>
      <UiAlert v-if="comments.query.error.value" variant="destructive" role="alert">
        <UiAlertDescription>{{ t('task.comment.error') }}</UiAlertDescription>
      </UiAlert>
      <ul class="flex flex-col gap-4">
        <li
          v-for="comment in comments.items.value"
          :id="`comment-${comment.id}`"
          :key="comment.id"
          tabindex="-1"
          class="flex scroll-mt-16 md:scroll-mt-12 flex-col gap-1 border-t pt-4"
        >
          <p class="text-xs text-muted-foreground">
            {{ heading(comment) }} ·
            {{ comment.by_orchestrator ? t('orchestrator.name') : (comment.user?.github_login ?? '') }}
            {{ format.relative(comment.created_at) }}
          </p>
          <template v-if="view(comment).key">
            <p>{{ t(view(comment).key!) }}</p>
            <MarkdownText
              v-if="view(comment).detail"
              :source="view(comment).detail!"
              class="text-muted-foreground"
            />
          </template>
          <MarkdownText v-else :source="comment.body" />
        </li>
      </ul>
      <div v-if="comments.query.hasNextPage.value">
        <UiButton
          variant="outline"
          size="sm"
          :disabled="comments.query.isLoading.value"
          @click="comments.query.loadNextPage()"
        >
          {{ t('states.loadMore') }}
        </UiButton>
      </div>
    </template>

    <form novalidate class="flex flex-col gap-3" @submit.prevent="submit">
      <UiField :data-invalid="!!fieldError">
        <UiFieldLabel for="comment-body">{{ t('task.comment.new') }}</UiFieldLabel>
        <UiTextarea
          id="comment-body"
          v-model="body"
          rows="3"
          :maxlength="commentMaxLength"
          :aria-invalid="!!fieldError"
        />
        <UiFieldError class="wrap-anywhere" :errors="[fieldError ?? undefined]" />
      </UiField>
      <div>
        <UiButton type="submit" size="sm" :disabled="busy">{{ t('task.comment.submit') }}</UiButton>
      </div>
    </form>
  </section>
</template>
