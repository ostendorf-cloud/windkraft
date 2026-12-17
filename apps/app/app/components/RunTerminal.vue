<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// A read-only terminal for one run. A finished run is read from its recording, a live run from the
// websocket, from the offset of the bytes that are already shown. The screen has the fixed size of the
// run. The lines are drawn as elements and only the visible ones, so the page needs no inline style
// element: the policy of the app (`style-src 'self'`) forbids it, and the DOM renderer of xterm.js needs it.
const props = defineProps<{ run: Schemas['Run'] }>()

const { t } = useI18n()
const { $api, $settings } = useNuxtApp()

const screen = shallowRef<TerminalScreen | null>(null)
const status = ref<FeedStatus>('loading')
const follow = ref(true)
const version = ref(0)
const scroller = ref<HTMLElement | null>(null)
const probe = ref<HTMLElement | null>(null)
const rowHeight = ref(20)
const scrollTop = ref(0)
const viewHeight = ref(600)
let feed: Feed | null = null
let observer: ResizeObserver | null = null

const total = computed(() => {
  void version.value
  return Math.max(screen.value?.lineCount ?? 0, props.run.rows)
})
const first = computed(() => Math.max(0, Math.floor(scrollTop.value / rowHeight.value) - 2))
const visible = computed(() => {
  void version.value
  const current = screen.value
  if (!current) return []
  const last = Math.min(total.value, first.value + Math.ceil(viewHeight.value / rowHeight.value) + 4)
  const rows: Span[][] = []
  for (let y = first.value; y < last; y += 1) rows.push(current.line(y))
  return rows
})

function spanStyle(span: Span): Record<string, string> {
  const style: Record<string, string> = {}
  if (span.fg) style.color = span.fg
  if (span.bg) style.backgroundColor = span.bg
  return style
}

function spanClass(span: Span): string[] {
  return [
    span.bold ? 'font-bold' : '',
    span.dim ? 'opacity-70' : '',
    span.italic ? 'italic' : '',
    span.underline ? 'underline' : '',
    span.strike ? 'line-through' : '',
  ].filter(Boolean)
}

function socketUrl(offset: number): string {
  const url = new URL(`/api/v1/runs/${props.run.id}/terminal`, $settings.api_url)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('offset', String(offset))
  return url.href
}

async function readRecording(offset: number): Promise<RecordingChunk> {
  const result = await $api.GET('/runs/{run_id}/recording', {
    params: { path: { run_id: props.run.id }, query: { offset } },
    parseAs: 'arrayBuffer',
  })
  const size = Number(result.response.headers.get('X-Recording-Size') ?? 0)
  return { bytes: new Uint8Array((result.data as ArrayBuffer | undefined) ?? new ArrayBuffer(0)), size }
}

async function isRunning(): Promise<boolean> {
  const result = await $api.GET('/sessions/{session_id}', {
    params: { path: { session_id: props.run.session_id } },
  })
  const current = result.data?.runs.find((item) => item.id === props.run.id)
  return current ? ['starting', 'running'].includes(current.state) : false
}

async function write(bytes: Uint8Array) {
  await screen.value?.write(bytes)
  version.value += 1
  if (follow.value) {
    await nextTick()
    scrollToEnd()
  }
}

function scrollToEnd() {
  const el = scroller.value
  if (el) el.scrollTop = el.scrollHeight
}

function onScroll() {
  scrollTop.value = scroller.value?.scrollTop ?? 0
}

watch(follow, (on) => {
  if (on) void nextTick(scrollToEnd)
})

onMounted(() => {
  screen.value = new TerminalScreen(props.run.cols, props.run.rows)
  rowHeight.value = probe.value?.offsetHeight || 20
  viewHeight.value = scroller.value?.clientHeight || 600
  if (scroller.value) {
    observer = new ResizeObserver(() => {
      viewHeight.value = scroller.value?.clientHeight || viewHeight.value
    })
    observer.observe(scroller.value)
  }
  feed = createFeed({
    readRecording,
    openSocket: (offset) => new WebSocket(socketUrl(offset)) as unknown as SocketLike,
    isRunning,
    write,
    onStatus: (next) => {
      status.value = next
    },
  })
  void feed.start(['starting', 'running'].includes(props.run.state))
})

onBeforeUnmount(() => {
  feed?.stop()
  observer?.disconnect()
  screen.value?.dispose()
})

const statusLabel = computed(() => t(`terminal.status.${status.value}`))
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('terminal.title', { attempt: run.attempt })">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="flex items-center gap-2 text-sm" role="status">
        <RotorMark v-if="status === 'live'" turning />
        <span class="font-medium">{{ statusLabel }}</span>
        <span class="text-muted-foreground tabular-nums">{{ run.cols }}×{{ run.rows }}</span>
      </p>
      <UiField orientation="horizontal" class="w-auto">
        <UiSwitch id="terminal-follow" v-model="follow" />
        <UiFieldLabel for="terminal-follow">{{ t('terminal.follow') }}</UiFieldLabel>
      </UiField>
    </div>
    <div
      ref="scroller"
      role="region"
      tabindex="0"
      :aria-label="t('terminal.region', { attempt: run.attempt })"
      aria-describedby="terminal-help"
      class="max-h-[70dvh] min-h-48 overflow-auto rounded-md border font-mono text-sm leading-5"
      :style="{ backgroundColor: 'var(--terminal-background)', color: 'var(--terminal-foreground)' }"
      @scroll.passive="onScroll"
    >
      <span ref="probe" class="invisible absolute block h-5" aria-hidden="true" />
      <div class="relative p-0" :style="{ height: `${total * rowHeight}px`, width: `${run.cols + 2}ch` }">
        <div
          class="absolute inset-x-0 top-0 px-[1ch]"
          :style="{ transform: `translateY(${first * rowHeight}px)` }"
        >
          <div v-for="(spans, index) in visible" :key="first + index" class="h-5 whitespace-pre">
            <span v-for="(span, n) in spans" :key="n" :class="spanClass(span)" :style="spanStyle(span)">{{
              span.text
            }}</span>
          </div>
        </div>
      </div>
    </div>
    <p id="terminal-help" class="text-sm text-muted-foreground">{{ t('terminal.help') }}</p>
  </section>
</template>
