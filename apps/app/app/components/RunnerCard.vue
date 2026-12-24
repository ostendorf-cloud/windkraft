<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Ellipsis, TriangleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// One runner at a glance: state, short messages, its programs and how full its host is. The long texts
// are in the details. The page keeps the dialogs: the card only says what the person chose.
const props = defineProps<{
  runner: Schemas['Runner']
  /** The live runs of this runner, or `null` while they are not known. */
  liveRuns: LiveRun[] | null
}>()
const emit = defineEmits<{
  enable: [enabled: boolean]
  /** A choice of the menu that opens a dialog, with the button of the menu for the focus afterwards. */
  dialog: [kind: 'metrics' | 'edit' | 'rotate' | 'remove', opener: HTMLElement]
  check: []
  signIn: [row: ProgramRow]
  help: [row: ProgramRow]
}>()

const { t, locale } = useI18n()
const { $settings } = useNuxtApp()
const boxNote = computed(() => runnerBoxNote(props.runner))
const format = useFormat()

const pause = computed(() => pauseView(props.runner))
const stateLabel = computed(() => {
  if (pause.value) return t(`runners.state.${pause.value.badge}`)
  if (props.runner.not_ready) return t('runners.state.notReady')
  return props.runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
})
const pauseText = computed(() => {
  const view = pause.value
  if (!view) return ''
  if (!view.until) return t(`runners.pause.${view.text}`, { count: view.count }, view.count)
  const work = t(`runners.outside.${view.text}`, { count: view.count }, view.count)
  return `${work} ${t('runners.outside.again', { time: format.dayTime(view.until) })}`
})
const stateVariant = computed(() => {
  if (pause.value) return 'outline'
  return props.runner.connected && !props.runner.not_ready ? 'secondary' : 'destructive'
})

const refused = computed(() => {
  const found = props.runner.refused
  return found && new Date(found.until).getTime() > Date.now() ? found : null
})
const refusedProjects = computed(() => heldOffProjects(props.runner))
const messages = computed(() => runnerMessages(props.runner))
const lines = computed(() => messageLines(messages.value))
function lineText(line: ProblemLine): string {
  const program = line.params.program
  // An agent type shows by its name, another program by its file name.
  const known =
    program === 'claude' || program === 'codex' || program === 'opencode' || program === 'antigravity'
  const text = t(`runners.message.${line.key}`, {
    ...line.params,
    ...(known ? { program: t(`signIn.agent.${program}`) } : {}),
  })
  return line.count > 1 ? t('runners.message.count', { text, count: line.count }) : text
}

const rows = computed(() => programRows(props.runner, props.liveRuns))

const bars = computed(() => {
  const view = metricsLineView(props.runner.metrics)
  const percents = metricBars(props.runner.metrics)
  if (!view || !percents) return []
  const orDash = (value: number | null, show: (v: number) => string) =>
    value === null ? t('runners.metrics.unknown') : show(value)
  const used = (value: number | null, total: number | null) =>
    `${orDash(value, format.gigabytes)} / ${orDash(total, format.gigabytes)}`
  return [
    {
      key: 'cpu',
      label: t('overview.hosts.cpu'),
      percent: percents.cpu,
      value: orDash(view.cpuPercent, format.percent),
    },
    {
      key: 'memory',
      label: t('overview.hosts.memory'),
      percent: percents.memory,
      value: used(view.memoryUsedGb, view.memoryTotalGb),
    },
    {
      key: 'disk',
      label: t('overview.hosts.disk'),
      percent: percents.disk,
      value: used(view.diskUsedGb, view.diskTotalGb),
    },
  ]
})

const uptime = computed(() => props.runner.metrics?.uptime_seconds ?? null)
/** The ends of the sign-ins that are not near: a near one shows on its row. */
const laterEnds = computed(() =>
  rows.value.flatMap((row) => {
    const end = signInEnd(row.signIn)
    return end && !end.warn ? [{ row, at: end.at }] : []
  }),
)
const hasDetails = computed(
  () =>
    uptime.value !== null ||
    !!props.runner.hours ||
    laterEnds.value.length > 0 ||
    !!props.runner.not_ready ||
    !!refused.value ||
    refusedProjects.value.length > 0 ||
    messages.value.length > 0,
)
const open = ref(false)

// A choice of the menu takes effect after the menu closed: its focus trap would take the focus from a dialog.
const menuButton = useTemplateRef<{ $el: HTMLElement }>('menuButton')
function openDialog(kind: 'metrics' | 'edit' | 'rotate' | 'remove') {
  chosen = () => emit('dialog', kind, menuButton.value!.$el)
}
let chosen: (() => void) | null = null
function closed() {
  const action = chosen
  chosen = null
  if (action) setTimeout(action)
}
</script>

<template>
  <UiCard class="min-w-0 gap-3 py-4">
    <UiCardContent class="@container flex min-w-0 flex-col gap-3 px-4">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 class="min-w-0 font-semibold wrap-anywhere">{{ runner.name }}</h2>
        <UiBadge :variant="stateVariant">{{ stateLabel }}</UiBadge>
        <span v-if="runner.priority !== 0" class="text-sm text-muted-foreground">{{
          t('runners.priority', { priority: runner.priority })
        }}</span>
        <span v-if="runner.version" class="text-sm text-muted-foreground wrap-anywhere">{{
          t('runner.version', { version: runner.version })
        }}</span>
        <span v-if="runner.last_seen_at" class="text-sm text-muted-foreground">{{
          t('runners.lastSeen', { time: format.relative(runner.last_seen_at) })
        }}</span>
        <div class="ml-auto flex items-center gap-2">
          <UiButton type="button" variant="outline" size="sm" @click="emit('enable', !runner.enabled)">
            {{ runner.enabled ? t('runner.pause.button') : t('runner.resume.button') }}
          </UiButton>
          <UiDropdownMenu>
            <UiDropdownMenuTrigger as-child>
              <UiButton
                ref="menuButton"
                variant="ghost"
                size="icon"
                :aria-label="t('runners.menu.actions', { name: runner.name })"
              >
                <Ellipsis />
              </UiButton>
            </UiDropdownMenuTrigger>
            <UiDropdownMenuContent align="end" class="max-w-64" @close-auto-focus="closed">
              <UiDropdownMenuItem v-if="runner.metrics" @select="openDialog('metrics')">{{
                t('runner.metrics.button')
              }}</UiDropdownMenuItem>
              <UiDropdownMenuItem :disabled="!runner.connected" @select="chosen = () => emit('check')">{{
                t('runners.menu.check')
              }}</UiDropdownMenuItem>
              <UiDropdownMenuItem @select="openDialog('edit')">{{
                t('runner.edit.button')
              }}</UiDropdownMenuItem>
              <UiDropdownMenuItem @select="openDialog('rotate')">{{
                t('runner.rotate.button')
              }}</UiDropdownMenuItem>
              <UiDropdownMenuItem
                variant="destructive"
                :disabled="runner.enabled"
                :aria-describedby="runner.enabled ? `runner-delete-hint-${runner.id}` : undefined"
                @select="openDialog('remove')"
                >{{ t('runner.delete.button') }}</UiDropdownMenuItem
              >
              <UiDropdownMenuLabel
                v-if="runner.enabled"
                :id="`runner-delete-hint-${runner.id}`"
                class="text-xs font-normal text-muted-foreground"
                >{{ t('runner.delete.hint') }}</UiDropdownMenuLabel
              >
            </UiDropdownMenuContent>
          </UiDropdownMenu>
        </div>
      </div>

      <p v-if="pause" class="text-sm wrap-anywhere" role="status" data-testid="runner-pause">
        {{ pauseText }}
      </p>
      <p v-if="runner.not_ready" class="text-sm text-destructive" data-testid="runner-not-ready">
        {{ t('runners.status.notReady', { cause: t(`runners.cause.${runner.not_ready.cause}`) }) }}
      </p>
      <p
        v-if="runner.enabled && !runner.connected && runner.last_seen_at"
        class="text-sm wrap-anywhere text-destructive"
        data-testid="runner-disconnected"
      >
        {{ t('runners.status.disconnected', { time: format.dateTime(runner.last_seen_at) }) }}
      </p>
      <p v-if="refused" class="text-sm text-destructive" data-testid="runner-refused">
        {{ t('runners.status.refused', { time: format.dateTime(refused.until) }) }}
      </p>
      <p
        v-for="entry in refusedProjects"
        :key="entry.project_id"
        class="min-w-0 text-sm break-words text-destructive [overflow-wrap:anywhere]"
        data-testid="runner-refused-project"
      >
        {{
          t('runners.status.refusedProject', {
            project: entry.project_name,
            time: format.dateTime(entry.until),
          })
        }}
      </p>
      <UiAlert
        v-if="boxNote === 'off' || boxNote === 'unavailable'"
        variant="destructive"
        role="note"
        class="min-w-0"
        data-testid="runner-box"
      >
        <TriangleAlert />
        <UiAlertTitle class="line-clamp-none">{{ t(`runner.box.${boxNote}.title`) }}</UiAlertTitle>
        <UiAlertDescription class="min-w-0 wrap-anywhere">
          <p>{{ t(`runner.box.${boxNote}.text`) }}</p>
          <p v-if="runner.boundary?.reason">
            {{ t('runner.box.reason', { reason: runner.boundary.reason }) }}
          </p>
        </UiAlertDescription>
      </UiAlert>
      <p
        v-else-if="boxNote === 'earlier'"
        class="text-sm wrap-anywhere text-muted-foreground"
        data-testid="runner-box"
      >
        {{ t('runner.box.earlier') }}
        <a
          :href="upgradeGuideUrl($settings.docs_url)"
          target="_blank"
          rel="noopener noreferrer"
          class="text-primary underline underline-offset-4"
          >{{ t('runner.box.upgradeGuide') }}</a
        >
      </p>
      <ul v-if="lines.length" class="text-sm" :aria-label="t('runner.problems')">
        <li
          v-for="(line, index) in lines"
          :key="index"
          class="wrap-anywhere"
          :class="line.level === 'hint' ? 'text-muted-foreground' : 'text-destructive'"
        >
          {{ lineText(line) }}
        </li>
      </ul>

      <ul v-if="rows.length" class="flex flex-col gap-4 @2xl:gap-2" :aria-label="t('runners.programs')">
        <RunnerProgramRow
          v-for="row in rows"
          :key="row.key"
          :row="row"
          :connected="runner.connected"
          @sign-in="emit('signIn', $event)"
          @help="emit('help', $event)"
          @check="emit('check')"
        />
      </ul>
      <p v-else class="text-sm text-muted-foreground">{{ t('runner.noCapacity') }}</p>

      <dl
        v-if="bars.length"
        class="grid gap-x-4 gap-y-2 text-sm @md:grid-cols-3"
        :aria-label="t('runners.metrics.label')"
        data-testid="runner-metrics"
      >
        <div
          v-for="bar in bars"
          :key="bar.key"
          class="grid min-w-0 grid-cols-[auto_1fr] content-start gap-x-2 gap-y-1"
        >
          <dt class="text-muted-foreground">{{ bar.label }}</dt>
          <dd class="text-right tabular-nums">{{ bar.value }}</dd>
          <dd v-if="bar.percent !== null" class="col-span-2">
            <UiProgress :model-value="bar.percent" :aria-label="bar.label" />
          </dd>
        </div>
      </dl>

      <UiCollapsible v-if="hasDetails" v-model:open="open">
        <UiCollapsibleTrigger as-child>
          <UiButton variant="ghost" size="sm" class="-ml-3">{{
            open ? t('host.runner.hide') : t('host.runner.show')
          }}</UiButton>
        </UiCollapsibleTrigger>
        <UiCollapsibleContent
          class="flex min-w-0 flex-col gap-2 pt-2 text-sm wrap-anywhere"
          data-testid="runner-details"
        >
          <template v-if="runner.hours">
            <p>{{ t('runners.details.hours', { zone: runner.hours.time_zone }) }}</p>
            <ul>
              <li v-for="(window, index) in runner.hours.windows" :key="index">
                {{ windowText(window, locale) }}
              </li>
            </ul>
          </template>
          <p v-if="uptime !== null">{{ t('runners.details.uptime', { time: format.duration(uptime) }) }}</p>
          <p v-for="end in laterEnds" :key="end.row.key">
            {{ t(`signIn.agent.${end.row.agentType}`)
            }}<template v-if="end.row.several"> {{ end.row.account }}</template
            >:
            {{ t('runner.signIn.ends', { date: format.date(end.at) }) }}
          </p>
          <template v-if="runner.not_ready">
            <p class="text-destructive">
              {{
                t('runner.notReady.since', {
                  time: format.dateTime(runner.not_ready.since),
                  reason: runner.not_ready.reason,
                })
              }}
            </p>
            <p>{{ t(`runner.notReady.advice.${runner.not_ready.cause}`) }}</p>
          </template>
          <p v-if="refused" class="text-destructive">
            {{ t('runner.refused', { time: format.dateTime(refused.until), reason: refused.reason }) }}
          </p>
          <p
            v-for="entry in refusedProjects"
            :key="entry.project_id"
            class="min-w-0 text-destructive [overflow-wrap:anywhere]"
          >
            {{
              t('runner.refusedProject', {
                project: entry.project_name,
                time: format.dateTime(entry.until),
                reason: entry.reason,
              })
            }}
          </p>
          <ul v-if="messages.length">
            <li
              v-for="(message, index) in messages"
              :key="index"
              :class="message.level === 'hint' ? 'text-muted-foreground' : 'text-destructive'"
            >
              {{ message.text }}
            </li>
          </ul>
        </UiCollapsibleContent>
      </UiCollapsible>
    </UiCardContent>
  </UiCard>
</template>
