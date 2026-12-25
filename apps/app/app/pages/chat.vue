<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The one conversation of the installation, the newest message at the end. The view and the search live
// in the URL.
definePageMeta({ ownOrchestratorNotice: true })
const { t } = useI18n()
const format = useFormat()
useHead({ title: () => t('chat.title') })

const viewParam = useQueryParam('view')
const view = computed(() => (viewParam.value === 'notes' ? 'notes' : 'messages'))
const views = ['messages', 'notes'] as const

const search = useQueryParam('q')
const typed = ref(search.value ?? '')
watch(search, (value) => (typed.value = value ?? ''))

const orchestrator = useOrchestratorQuery()
const list = useOrchestratorMessagesQuery(() => search.value ?? '')
const days = computed(() => conversationDays(list.pages.value))
const empty = computed(() => days.value.length === 0)
const status = computed<ViewStatus>(() => {
  if (list.query.status.value === 'pending') return 'loading'
  return list.query.status.value === 'error' && empty.value ? 'error' : 'content'
})
const correctable = computed(() => (orchestrator.data.value?.mode ?? 'off') !== 'off')

// The newest message is at the end: the page opens there, and follows a new one when the person is there.
const end = useTemplateRef<HTMLElement>('end')
const newest = computed(() => list.items.value[0]?.id)
function atEnd(): boolean {
  return window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 200
}
function toEnd() {
  void nextTick(() => end.value?.scrollIntoView({ block: 'end' }))
}
// The state line above the messages moves them down, so the first jump waits for it too.
const settled = computed(() => orchestrator.status.value !== 'pending')
let opened = false
watch(
  [newest, settled],
  ([id, ready]) => {
    if (!id || !ready || search.value || view.value !== 'messages') return
    if (!opened || atEnd()) toEnd()
    opened = true
  },
  { immediate: true },
)
onMounted(() => {
  if (newest.value && settled.value) toEnd()
})

const decisions = useTemplateRef<{
  open: (entry: Schemas['OrchestratorLogEntry'], kind: 'takeBack') => void
}>('decisions')

function dayLabel(date: string): string {
  return format.date(`${date}T12:00:00`)
}
</script>

<template>
  <ViewFrame
    width="reading"
    :title="t('chat.title')"
    :status="view === 'notes' ? 'content' : status"
    :error="view === 'notes' ? undefined : list.query.error.value"
    @retry="list.query.refetch()"
  >
    <template #filters>
      <div role="group" :aria-label="t('chat.viewLabel')" class="flex flex-wrap gap-2">
        <UiButton
          v-for="value in views"
          :key="value"
          size="sm"
          :variant="view === value ? 'default' : 'outline'"
          :aria-pressed="view === value"
          @click="viewParam = value === 'messages' ? null : value"
        >
          {{ t(`chat.view.${value}`) }}
        </UiButton>
      </div>
    </template>
    <template #switch>
      <OrchestratorNotice link />
      <ChatState />
      <form
        v-if="view === 'messages'"
        role="search"
        class="flex flex-wrap items-center gap-2"
        @submit.prevent="search = typed.trim() || null"
      >
        <UiInput
          v-model="typed"
          type="search"
          maxlength="200"
          class="min-w-0 flex-1"
          :aria-label="t('chat.search.label')"
          @update:model-value="!$event && (search = null)"
        />
        <UiButton type="submit" variant="outline">{{ t('chat.search.submit') }}</UiButton>
      </form>
    </template>

    <ChatNotes v-if="view === 'notes'" />
    <div v-else class="flex min-w-0 flex-col gap-6">
      <div v-if="list.query.hasNextPage.value">
        <UiButton variant="outline" :disabled="list.query.isLoading.value" @click="list.query.loadNextPage()">
          {{ t('chat.older') }}
        </UiButton>
      </div>
      <UiEmpty v-if="empty" class="border border-dashed">
        <UiEmptyHeader>
          <UiEmptyTitle>{{ search ? t('chat.search.none') : t('chat.empty.title') }}</UiEmptyTitle>
          <UiEmptyDescription>{{
            search ? t('chat.search.noneText') : t('chat.empty.text')
          }}</UiEmptyDescription>
        </UiEmptyHeader>
      </UiEmpty>
      <section v-for="day in days" :key="day.date" class="flex min-w-0 flex-col gap-3">
        <h2 class="text-sm font-semibold text-muted-foreground">{{ dayLabel(day.date) }}</h2>
        <ChatMessage
          v-for="message in day.messages"
          :key="message.id"
          :message="message"
          :correctable="correctable"
          @take-back="decisions?.open($event, 'takeBack')"
        />
        <ChatDayLine v-if="day.counts.length > 0" :counts="day.counts" />
      </section>
    </div>
    <template #dialogs>
      <OrchestratorDecisions ref="decisions" />
      <div v-if="view === 'messages'" ref="end">
        <ChatField @sent="toEnd" />
      </div>
    </template>
  </ViewFrame>
</template>
