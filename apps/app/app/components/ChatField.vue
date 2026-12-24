<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Send } from '@lucide/vue'

// One field for everything. With the orchestrator on, the text goes into the conversation. With it off,
// the text becomes a task in the project the person picks, without an agent.
/** `link` offers the way to the conversation, for a page that does not show it. */
defineProps<{ link?: boolean }>()
const emit = defineEmits<{ sent: [] }>()

const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const orchestrator = useOrchestratorQuery()
const chat = useChatMutations()
const tasks = useTaskMutations()
const projects = useProjectListQuery(false)
const id = useId()

const text = ref('')
const project = ref('')
const projectError = ref<string>()
const sent = ref(false)

const off = computed(() => orchestrator.data.value?.mode === 'off')
const ready = computed(() => orchestrator.data.value !== undefined)
const busy = computed(
  () => chat.post.asyncStatus.value === 'loading' || tasks.create.asyncStatus.value === 'loading',
)
const sendable = computed(() => ready.value && canSend(text.value, busy.value))
const projectOptions = computed(() => [
  { value: '', label: t('chat.field.pick') },
  ...projects.items.value.map((item) => ({ value: item.id, label: item.name })),
])
const noProjects = computed(
  () => projects.query.status.value === 'success' && projects.items.value.length === 0,
)
// With one project there is nothing to choose.
watch(
  () => projects.items.value,
  (items) => {
    if (!project.value && items.length === 1) project.value = items[0]!.id
  },
  { immediate: true },
)

async function send() {
  if (!sendable.value) return
  projectError.value = undefined
  if (off.value && !project.value) {
    projectError.value = 'errors.field.required'
    return
  }
  sent.value = false
  try {
    if (off.value) {
      const task = await tasks.create.mutateAsync({
        project_id: project.value,
        ...taskFromText(text.value),
        state: 'new',
      })
      notify.success(t('chat.field.created', { number: task.number }), {
        label: t('chat.field.openTask'),
        onClick: () => void navigateTo(localePath(`/tasks/${task.id}`)),
      })
    } else {
      await chat.post.mutateAsync({ body: text.value.trim() })
      sent.value = true
      emit('sent')
    }
    text.value = ''
  } catch (error) {
    // The text stays in the field.
    notify.failure(error)
  }
}

function onKeydown(event: KeyboardEvent) {
  if (isSendShortcut(event)) {
    event.preventDefault()
    void send()
  }
}
</script>

<template>
  <form class="flex flex-col gap-2" novalidate @submit.prevent="send">
    <UiLabel :for="id" class="text-lg font-semibold">{{ t('chat.field.label') }}</UiLabel>
    <UiTextarea
      :id="id"
      v-model="text"
      rows="3"
      class="max-h-80"
      :maxlength="messageMaxLength"
      :aria-describedby="`${id}-hint`"
      @keydown="onKeydown"
    />
    <SelectField
      v-if="off && !noProjects"
      v-model="project"
      :label="t('chat.field.project')"
      :options="projectOptions"
      :error="projectError"
      required
    />
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p :id="`${id}-hint`" class="min-w-0 text-sm text-muted-foreground">
        <template v-if="off">
          {{ noProjects ? t('chat.field.noProject') : t('chat.field.offHint') }}
          <NuxtLink
            :to="localePath(noProjects ? '/projects' : '/settings')"
            class="underline underline-offset-4"
          >
            {{ noProjects ? t('chat.field.createProject') : t('chat.field.offLink') }}
          </NuxtLink>
        </template>
        <template v-else>{{ t('chat.field.hint') }}</template>
      </p>
      <UiButton type="submit" :disabled="!sendable || (off && noProjects)">
        <Send />
        <template v-if="busy">{{ t('chat.field.sending') }}</template>
        <template v-else>{{ off ? t('chat.field.create') : t('chat.field.send') }}</template>
      </UiButton>
    </div>
    <UiAlert
      v-if="orchestrator.status.value === 'error' && !orchestrator.data.value"
      variant="destructive"
      role="alert"
    >
      <UiAlertDescription>
        <p>{{ t(describeFailure(orchestrator.error.value).messageKey) }}</p>
        <UiButton type="button" variant="outline" size="sm" class="mt-3" @click="orchestrator.refetch()">
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <p v-if="sent && link" role="status" class="text-sm">
      {{ t('chat.field.sent') }}
      <NuxtLink :to="localePath('/chat')" class="text-primary underline underline-offset-4">
        {{ t('chat.field.openChat') }}
      </NuxtLink>
    </p>
  </form>
</template>
