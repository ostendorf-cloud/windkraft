<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Paperclip, Send, X } from '@lucide/vue'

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
const format = useFormat()
const attached = useChatFiles()
const picker = useTemplateRef<HTMLInputElement>('picker')
const dragging = ref(false)

const text = ref('')
const project = ref('')
const projectError = ref<string>()
const sent = ref(false)

const off = computed(() => orchestrator.data.value?.mode === 'off')
const ready = computed(() => orchestrator.data.value !== undefined)
const busy = computed(
  () => chat.post.asyncStatus.value === 'loading' || tasks.create.asyncStatus.value === 'loading',
)
// Only the orchestrator gets files: with it off the field takes none.
const takesFiles = computed(() => ready.value && !off.value)
const sendable = computed(
  () => ready.value && canSend(text.value, busy.value) && (off.value || attached.settled.value),
)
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
      const fileIds = attached.ids.value
      await chat.post.mutateAsync({
        body: text.value.trim(),
        ...(fileIds.length > 0 ? { file_ids: fileIds } : {}),
      })
      // A file added while the message was on its way stays for the next one.
      attached.clear(fileIds)
      sent.value = true
      emit('sent')
    }
    text.value = ''
  } catch (error) {
    // The text stays in the field.
    notify.failure(error)
  }
}

function stateText(file: { state: string }): string {
  return file.state === 'ready' ? t('chat.files.ready') : t('chat.files.uploading')
}

function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  attached.add(Array.from(input.files ?? []))
  // The same file can be picked again after it was removed.
  input.value = ''
}

// Spreadsheets and word processors put a picture of the copied text on the clipboard too.
// Such a paste is meant as text: it goes into the field, and no file is taken.
function onPaste(event: ClipboardEvent) {
  if (event.clipboardData?.types.includes('text/plain')) return
  takeFiles(event, event.clipboardData)
}

function takeFiles(event: Event, data: DataTransfer | null) {
  if (!takesFiles.value || !data || data.files.length === 0) return
  event.preventDefault()
  attached.add(Array.from(data.files))
}

function onDragover(event: DragEvent) {
  if (!takesFiles.value || !event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  dragging.value = true
}

function onDrop(event: DragEvent) {
  dragging.value = false
  takeFiles(event, event.dataTransfer)
}

function onKeydown(event: KeyboardEvent) {
  if (isSendShortcut(event)) {
    event.preventDefault()
    void send()
  }
}
</script>

<template>
  <form
    class="flex flex-col gap-2 rounded-md"
    :class="{ 'ring-2 ring-ring': dragging }"
    novalidate
    @submit.prevent="send"
    @dragover="onDragover"
    @dragleave="dragging = false"
    @drop="onDrop"
  >
    <UiLabel :for="id" class="text-lg font-semibold">{{ t('chat.field.label') }}</UiLabel>
    <UiTextarea
      :id="id"
      v-model="text"
      rows="3"
      class="max-h-80"
      :maxlength="messageMaxLength"
      :aria-describedby="`${id}-hint`"
      @keydown="onKeydown"
      @paste="onPaste"
    />
    <template v-if="takesFiles">
      <ul
        v-if="attached.files.value.length > 0"
        :aria-label="t('chat.files.label')"
        class="flex flex-col gap-2"
      >
        <li
          v-for="file in attached.files.value"
          :key="file.key"
          class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-md border p-2 text-sm"
        >
          <div class="min-w-0 flex-1">
            <p class="wrap-anywhere">{{ file.name }}</p>
            <p v-if="file.problem" role="alert" class="text-destructive">{{ t(file.problem) }}</p>
            <p v-else role="status" class="text-muted-foreground">
              {{ format.bytes(file.size) }} · {{ stateText(file) }}
            </p>
          </div>
          <UiButton
            v-if="file.state === 'failed' && file.retryable"
            type="button"
            variant="outline"
            size="sm"
            class="max-md:min-h-11"
            :aria-label="t('chat.files.retryName', { name: file.name })"
            @click="attached.retry(file.key)"
          >
            {{ t('chat.files.retry') }}
          </UiButton>
          <UiButton
            type="button"
            variant="ghost"
            size="sm"
            class="max-md:min-h-11"
            :aria-label="t('chat.files.removeName', { name: file.name })"
            @click="attached.remove(file.key)"
          >
            <X aria-hidden="true" />
            {{ t('chat.files.remove') }}
          </UiButton>
        </li>
      </ul>
      <div v-if="attached.refused.value.length > 0" role="alert" class="text-sm text-destructive">
        <p v-for="(item, index) in attached.refused.value" :key="index" class="wrap-anywhere">
          {{ t(item.problem, { name: item.name }) }}
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <input
          ref="picker"
          type="file"
          multiple
          :accept="fileAccept"
          class="hidden"
          data-testid="chat-file-input"
          @change="onPick"
        />
        <UiButton type="button" variant="outline" size="sm" class="max-md:min-h-11" @click="picker?.click()">
          <Paperclip aria-hidden="true" />
          {{ t('chat.files.add') }}
        </UiButton>
        <p class="min-w-0 text-sm text-muted-foreground">{{ t('chat.files.hint') }}</p>
      </div>
    </template>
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
