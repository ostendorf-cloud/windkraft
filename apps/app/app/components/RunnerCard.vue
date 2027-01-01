<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Server, TriangleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// One runner at a glance: state, what is wrong, its programs with their slots and how full its host is. The
// rest is in the details and in the menu. The page keeps the dialogs: the card only says what the person chose.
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
// A runner without a connection says when the server heard from it, its version stands in the details.
const unreachable = computed(
  () => !pause.value && !props.runner.connected && !props.runner.not_ready && !!props.runner.last_seen_at,
)
const summary = computed(() => {
  if (unreachable.value)
    return t('runners.status.lastContact', { time: format.relative(props.runner.last_seen_at) })
  return [
    stateLabel.value,
    props.runner.version ? t('runner.version', { version: props.runner.version }) : '',
  ]
    .filter(Boolean)
    .join(', ')
})
/** The line is red only when no other part of the card says what is wrong. */
const quiet = computed(
  () => !!pause.value || unreachable.value || (props.runner.connected && !props.runner.not_ready),
)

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
  // The unit stands once, behind the total.
  const used = (value: number | null, total: number | null) =>
    `${orDash(value, (size) => format.number(Math.round(size)))} / ${orDash(total, (size) => format.gigabytes(Math.round(size)))}`
  return [
    {
      key: 'cpu',
      label: t('overview.hosts.cpu'),
      percent: percents.cpu,
      value: orDash(view.cpuPercent, format.percent),
    },
    {
      key: 'memory',
      label: t('runners.metrics.memory'),
      percent: percents.memory,
      value: used(view.memoryUsedGb, view.memoryTotalGb),
    },
    {
      key: 'disk',
      label: t('runners.metrics.disk'),
      percent: percents.disk,
      value: used(view.diskUsedGb, view.diskTotalGb),
    },
  ]
})

/** How full a host may be before its bar warns. */
const nearlyFull = 80
const signedIn = computed(() =>
  rows.value.filter(
    (row) => hasLogin(row.agentType) && !programMissing(props.runner, row.agentType, row.signIn),
  ),
)

const uptime = computed(() => props.runner.metrics?.uptime_seconds ?? null)
/** The ends of the sign-ins that are not near: a near one shows on its row. */
const laterEnds = computed(() =>
  rows.value.flatMap((row) => {
    const end = signInEnd(row.signIn)
    return end && !end.warn ? [{ row, at: end.at }] : []
  }),
)
const open = ref(false)
</script>

<template>
  <UiCard class="min-w-0 gap-3 py-5">
    <UiCardContent class="@container flex min-w-0 flex-col gap-3 px-5">
      <div class="flex items-center gap-3">
        <span
          class="inline-flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/15 text-primary"
          aria-hidden="true"
        >
          <Server class="size-4" />
        </span>
        <div class="min-w-0 flex-1">
          <h2 class="text-base leading-snug font-semibold wrap-anywhere">{{ runner.name }}</h2>
          <p
            class="text-sm wrap-anywhere"
            :class="quiet ? 'text-muted-foreground' : 'text-destructive'"
            data-testid="runner-state"
          >
            {{ summary }}
          </p>
        </div>
        <div class="self-start">
          <RowMenu v-slot="{ choose }" :name="runner.name">
            <UiDropdownMenuItem @select="open = !open">{{
              open ? t('host.runner.hide') : t('host.runner.show')
            }}</UiDropdownMenuItem>
            <UiDropdownMenuItem @select="emit('enable', !runner.enabled)">{{
              runner.enabled ? t('runner.pause.button') : t('runner.resume.button')
            }}</UiDropdownMenuItem>
            <UiDropdownMenuItem
              v-if="runner.metrics"
              @select="choose((button) => emit('dialog', 'metrics', button))"
              >{{ t('runner.metrics.button') }}</UiDropdownMenuItem
            >
            <UiDropdownMenuItem :disabled="!runner.connected" @select="choose(() => emit('check'))">{{
              t('runners.menu.check')
            }}</UiDropdownMenuItem>
            <UiDropdownMenuItem @select="choose((button) => emit('dialog', 'edit', button))">{{
              t('runner.edit.button')
            }}</UiDropdownMenuItem>
            <UiDropdownMenuItem @select="choose((button) => emit('dialog', 'rotate', button))">{{
              t('runner.rotate.button')
            }}</UiDropdownMenuItem>
            <UiDropdownMenuItem
              variant="destructive"
              :disabled="runner.enabled"
              :aria-describedby="runner.enabled ? `runner-delete-hint-${runner.id}` : undefined"
              @select="choose((button) => emit('dialog', 'remove', button))"
              >{{ t('runner.delete.button') }}</UiDropdownMenuItem
            >
            <UiDropdownMenuLabel
              v-if="runner.enabled"
              :id="`runner-delete-hint-${runner.id}`"
              class="text-xs font-normal text-muted-foreground"
              >{{ t('runner.delete.hint') }}</UiDropdownMenuLabel
            >
          </RowMenu>
        </div>
      </div>

      <p v-if="pause" class="text-sm wrap-anywhere" role="status" data-testid="runner-pause">
        {{ pauseText }}
      </p>
      <p v-if="runner.not_ready" class="text-sm text-destructive" data-testid="runner-not-ready">
        {{ t('runners.status.notReady', { cause: t(`runners.cause.${runner.not_ready.cause}`) }) }}
      </p>
      <div
        v-if="!pause && !runner.connected"
        class="rounded-lg border border-destructive/50 bg-destructive/5 px-3.5 py-3 text-sm wrap-anywhere text-destructive"
        data-testid="runner-disconnected"
      >
        {{
          runner.last_seen_at
            ? t('runners.status.disconnected', { time: format.dateTime(runner.last_seen_at) })
            : t('runners.status.neverConnected')
        }}
      </div>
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

      <ul v-if="rows.length" class="-mb-3 flex flex-col" :aria-label="t('runners.programs')">
        <RunnerProgramRow
          v-for="row in rows"
          :key="row.key"
          :row="row"
          :runner="runner"
          @sign-in="emit('signIn', $event)"
          @help="emit('help', $event)"
          @check="emit('check')"
        />
      </ul>
      <p v-else class="text-sm text-muted-foreground">{{ t('runner.noCapacity') }}</p>

      <dl
        v-if="bars.length"
        class="grid grid-cols-3 gap-x-3 pt-2 text-[13px] @md:gap-x-5"
        :aria-label="t('runners.metrics.label')"
        data-testid="runner-metrics"
      >
        <div v-for="bar in bars" :key="bar.key" class="flex min-w-0 flex-col gap-y-1.5">
          <div class="flex min-w-0 flex-col @md:flex-row @md:justify-between @md:gap-2">
            <dt class="truncate text-muted-foreground">{{ bar.label }}</dt>
            <dd class="tabular-nums">{{ bar.value }}</dd>
          </div>
          <dd v-if="bar.percent !== null">
            <UiProgress
              :model-value="bar.percent"
              :aria-label="bar.label"
              class="h-1.5 *:rounded-full"
              :class="bar.percent >= nearlyFull ? 'bg-muted *:bg-(--pace-soon)' : 'bg-muted'"
            />
          </dd>
        </div>
      </dl>
      <p
        v-else-if="runner.connected"
        class="pt-2 text-sm text-muted-foreground"
        data-testid="runner-no-metrics"
      >
        {{ t('overview.hosts.noMetrics') }}
      </p>

      <UiCollapsible v-model:open="open">
        <UiCollapsibleContent
          class="flex min-w-0 flex-col gap-2 border-t pt-3 text-sm wrap-anywhere"
          data-testid="runner-details"
        >
          <p v-if="runner.platform" class="flex items-center gap-2" data-testid="runner-platform">
            <PlatformLogo :platform="runner.platform" />
            <span aria-hidden="true">{{ t(`runners.platform.${runner.platform}`) }}</span>
          </p>
          <p v-if="unreachable && runner.version">{{ t('runner.version', { version: runner.version }) }}</p>
          <p v-if="runner.last_seen_at">
            {{ t('runners.lastSeen', { time: format.relative(runner.last_seen_at) }) }}
          </p>
          <p v-if="runner.priority !== 0">{{ t('runners.priority', { priority: runner.priority }) }}</p>
          <ul v-if="signedIn.length > 0" class="flex flex-col gap-1">
            <li v-for="row in signedIn" :key="row.key" class="flex flex-wrap items-center gap-2">
              {{ t(`signIn.agent.${row.agentType}`)
              }}<template v-if="row.account"> {{ row.account }}</template>
              <UiBadge :variant="signInVariant(signInBadge(row.signIn))" :data-testid="`sign-in-${row.id}`">{{
                t(signInKeys[signInBadge(row.signIn)])
              }}</UiBadge>
            </li>
          </ul>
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
          <RunnerStart />
        </UiCollapsibleContent>
      </UiCollapsible>
    </UiCardContent>
  </UiCard>
</template>
