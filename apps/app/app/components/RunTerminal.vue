<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Square } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

// A terminal for one run. It is read only, except while the run waits for input at start: then the keys of
// a person go to the agent. A finished run is read from its recording as a stream, a live run from
// the websocket, from the offset of the bytes that are already shown. The screen has the fixed size of the
// run. The lines are drawn as elements and only the visible ones, so the page needs no inline style
// element: the policy of the app (`style-src 'self'`) forbids it, and the DOM renderer of xterm.js needs it.
const props = defineProps<{ run: Schemas['Run'] }>()
const emit = defineEmits<{ stop: [] }>()

const { t } = useI18n()
const { $api, $settings } = useNuxtApp()
const format = useFormat()
const notify = useNotify()

const screen = shallowRef<TerminalScreen | null>(null)
const status = ref<FeedStatus>('loading')
const errorCode = ref<FeedErrorCode>('unknown')
const progress = ref<{ shown: number; total: number } | null>(null)
const follow = ref(true)
const version = ref(0)
const lost = ref(0)
const scroller = ref<HTMLElement | null>(null)
const probe = ref<HTMLElement | null>(null)
const rowHeight = ref(20)
const scrollTop = ref(0)
const viewHeight = ref(600)
let feed: Feed | null = null
let refusedTimer: ReturnType<typeof setTimeout> | undefined
let observer: ResizeObserver | null = null

const total = computed(() => {
  void version.value
  return screen.value?.contentLines ?? 0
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
    // A character of two columns gets a box of two columns, whatever the font makes of it.
    span.wide ? 'inline-block w-[2ch] overflow-hidden align-top' : '',
  ].filter(Boolean)
}

function socketUrl(offset: number): string {
  // The API may live below a path, so the address is joined and not resolved.
  const url = new URL(`${$settings.api_url}/v1/runs/${props.run.id}/terminal`)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('offset', String(offset))
  return url.href
}

async function readRecording(offset: number): Promise<RecordingStream> {
  let result
  try {
    result = await $api.GET('/runs/{run_id}/recording', {
      params: { path: { run_id: props.run.id }, query: { offset } },
      parseAs: 'stream',
    })
  } catch (error) {
    // The client throws for an answer that is not a success.
    throw new FeedError(error instanceof ApiError && error.status === 404 ? 'recording_expired' : 'unknown')
  }
  if (!result.response.ok)
    throw new FeedError(result.response.status === 404 ? 'recording_expired' : 'unknown')
  const size = Number(result.response.headers.get('X-Recording-Size') ?? props.run.recording_size)
  return { stream: (result.data as ReadableStream<Uint8Array> | undefined) ?? null, size }
}

async function runState(): Promise<'running' | 'ended' | 'missing'> {
  let result
  try {
    result = await $api.GET('/sessions/{session_id}', {
      params: { path: { session_id: props.run.session_id } },
    })
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return 'missing'
    throw error
  }
  if (result.response.status === 404) return 'missing'
  const current = result.data?.runs.find((item) => item.id === props.run.id)
  if (!current) return 'missing'
  return ['starting', 'running'].includes(current.state) ? 'running' : 'ended'
}

const pause = () => new Promise<void>((resolve) => setTimeout(resolve, 0))

async function write(bytes: Uint8Array) {
  // A large recording goes to the parser in slices, so that the page stays responsive.
  await screen.value?.writeSliced(bytes, pause)
  lost.value = screen.value?.linesLost ?? 0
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

/** Scrolling away from the end stops following. Reaching the end again follows again. */
function onScroll() {
  const el = scroller.value
  if (!el) return
  scrollTop.value = el.scrollTop
  follow.value = el.scrollHeight - el.scrollTop - el.clientHeight <= 4
}

watch(follow, (on) => {
  if (on) void nextTick(scrollToEnd)
})

const refused = ref<string | null>(null)
const refusedText = computed(() => {
  switch (refused.value) {
    case null:
      return null
    case 'not_waiting':
      return t('terminal.waiting.refused.not_waiting')
    case 'too_large':
      return t('terminal.waiting.refused.too_large')
    case 'rate_limited':
      return t('terminal.waiting.refused.rate_limited')
    default:
      return t('terminal.waiting.refused.unknown')
  }
})

function onInputRefused(reason: string) {
  refused.value = reason
  clearTimeout(refusedTimer)
  refusedTimer = setTimeout(() => {
    refused.value = null
  }, 5000)
}

function sendInput(text: string) {
  if (!waiting.value) return
  for (const piece of inputPieces(text)) if (!feed?.sendInput(piece)) break
}

function onKeydown(event: KeyboardEvent) {
  if (!waiting.value) return
  const bytes = keyBytes(event)
  if (bytes === null) return
  event.preventDefault()
  sendInput(bytes)
}

function onPaste(event: ClipboardEvent) {
  if (!waiting.value) return
  event.preventDefault()
  sendInput(event.clipboardData?.getData('text') ?? '')
}

function pageHide() {
  feed?.suspend()
}
function pageShow() {
  feed?.resume()
}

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
  window.addEventListener('pagehide', pageHide)
  window.addEventListener('pageshow', pageShow)
  feed = createFeed({
    readRecording,
    openSocket: (offset) => new WebSocket(socketUrl(offset)) as unknown as SocketLike,
    runState,
    write,
    onInputRefused,
    onStatus: (next, code) => {
      status.value = next
      if (next === 'error') errorCode.value = code ?? 'unknown'
      if (next !== 'loading') progress.value = null
    },
    onProgress: (shown, size) => {
      if (size > shown && !isLive.value) progress.value = { shown, total: size }
    },
  })
  void feed.start(isLive.value)
})

onBeforeUnmount(() => {
  window.removeEventListener('pagehide', pageHide)
  window.removeEventListener('pageshow', pageShow)
  clearTimeout(refusedTimer)
  feed?.stop()
  observer?.disconnect()
  screen.value?.dispose()
})

const isLive = computed(() => ['starting', 'running'].includes(props.run.state))
/** The run waits for input at start: the terminal takes keys. */
const waiting = computed(() => isLive.value && !!props.run.waiting_since)
const statusLabel = computed(() => t(`terminal.status.${status.value}`))

/** The whole recording as a file. It is read again from the server, with every byte, not only what shows. */
async function download() {
  const result = await $api.GET('/runs/{run_id}/recording', {
    params: { path: { run_id: props.run.id }, query: { offset: 0 } },
    parseAs: 'blob',
  })
  if (!result.response.ok || !result.data) {
    notify.error(t('terminal.downloadFailed'))
    return
  }
  const url = URL.createObjectURL(result.data as Blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `run-${props.run.attempt}.log`
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}

/** The text of every line that is kept, without colors. */
async function copyAll() {
  try {
    await navigator.clipboard.writeText(screen.value?.text() ?? '')
    notify.success(t('terminal.copied'))
  } catch {
    notify.error(t('terminal.copyFailed'))
  }
}
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('terminal.title', { attempt: run.attempt })">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="flex items-center gap-2 text-sm" role="status">
        <RotorMark v-if="status === 'live'" turning />
        <span class="font-medium">{{ statusLabel }}</span>
        <span v-if="progress" class="text-muted-foreground tabular-nums">
          {{
            t('terminal.progress', {
              shown: format.bytes(progress.shown),
              total: format.bytes(progress.total),
            })
          }}
        </span>
        <span class="text-muted-foreground tabular-nums">{{ run.cols }}×{{ run.rows }}</span>
      </p>
      <div class="flex flex-wrap items-center gap-3">
        <UiButton type="button" variant="outline" size="sm" @click="copyAll">{{
          t('terminal.copyAll')
        }}</UiButton>
        <UiButton type="button" variant="outline" size="sm" @click="download">
          {{ t('terminal.download') }}
        </UiButton>
        <UiField orientation="horizontal" class="w-auto">
          <UiSwitch id="terminal-follow" v-model="follow" />
          <UiFieldLabel for="terminal-follow">{{ t('terminal.follow') }}</UiFieldLabel>
        </UiField>
      </div>
    </div>
    <UiAlert v-if="waiting" role="status" data-testid="terminal-waiting">
      <UiAlertTitle>{{ t('terminal.waiting.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ t('terminal.waiting.hint') }}</p>
        <p v-if="run.waiting_reason" class="mt-1 break-words">
          {{ t('terminal.waiting.reason', { reason: run.waiting_reason }) }}
        </p>
        <UiButton type="button" variant="outline" size="sm" class="mt-3" @click="emit('stop')">
          <Square />
          {{ t('run.stop.button') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <p v-if="refusedText" role="status" class="text-sm text-destructive">{{ refusedText }}</p>
    <UiAlert v-if="status === 'error'" variant="destructive" role="alert">
      <UiAlertDescription>
        {{ errorCode === 'unknown' ? t('terminal.status.error') : t(`terminal.error.${errorCode}`) }}
      </UiAlertDescription>
    </UiAlert>
    <p v-else-if="status === 'empty'" class="text-sm text-muted-foreground">{{ t('terminal.empty') }}</p>
    <p v-if="lost > 0" class="text-sm text-muted-foreground">{{ t('terminal.lost', { count: lost }) }}</p>
    <div
      ref="scroller"
      role="region"
      tabindex="0"
      :aria-label="t('terminal.region', { attempt: run.attempt })"
      aria-describedby="terminal-help"
      class="max-h-[70dvh] min-h-48 overflow-auto rounded-md border font-mono text-sm leading-5"
      :style="{ backgroundColor: 'var(--terminal-background)', color: 'var(--terminal-foreground)' }"
      @scroll.passive="onScroll"
      @keydown="onKeydown"
      @paste="onPaste"
    >
      <span ref="probe" class="invisible absolute block h-5" aria-hidden="true" />
      <div class="relative p-0" :style="{ height: `${total * rowHeight}px`, width: `${run.cols + 2}ch` }">
        <div
          class="absolute inset-x-0 top-0 px-[1ch]"
          :style="{ transform: `translateY(${first * rowHeight}px)` }"
        >
          <div
            v-for="(spans, index) in visible"
            :key="first + index"
            :data-row="first + index"
            class="h-5 whitespace-pre"
          >
            <span v-for="(span, n) in spans" :key="n" :class="spanClass(span)" :style="spanStyle(span)">{{
              span.text
            }}</span>
          </div>
        </div>
      </div>
    </div>
    <p id="terminal-help" class="text-sm text-muted-foreground">
      {{ waiting ? t('terminal.helpInput') : t('terminal.help') }}
    </p>
    <section v-if="run.last_screen" class="flex flex-col gap-2" :aria-label="t('terminal.lastScreen')">
      <h3 class="text-sm font-semibold">{{ t('terminal.lastScreen') }}</h3>
      <pre
        data-testid="last-screen"
        class="max-h-64 overflow-auto rounded-md border bg-muted p-3 font-mono text-xs whitespace-pre-wrap"
        tabindex="0"
        >{{ run.last_screen }}</pre>
    </section>
  </section>
</template>
