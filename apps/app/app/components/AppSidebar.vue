<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  ArrowDownToLine,
  BookMarked,
  ChartNoAxesColumn,
  Folder,
  House,
  Inbox,
  List,
  MessageSquare,
  Package,
  Plug,
  Server,
  SquareTerminal,
  Workflow,
} from '@lucide/vue'

// The menu: three entries without a group, then the work, the operation and the setup. What has no entry
// is reached from one: Board from Tasks, Hosts from Runners, Orchestrator from Inbox, Activity from Overview.
const { t } = useI18n()
const session = useSessionStore()
const route = useRoute()
const localePath = useLocalePath()
const inboxCount = useInboxCountQuery()
const incomingCount = useIncomingCountQuery()

// The overview is the root of the locale: it is active on that path only, every other path starts with it.
function active(path: string): boolean {
  if (path === '/') return route.path === localePath('/') || route.path === `${localePath('/')}/`
  const target = localePath(path)
  return route.path === target || route.path.startsWith(`${target}/`)
}

const layout = [
  {
    id: 'start',
    entries: [
      { to: '/', icon: House, labelKey: 'nav.overview' },
      { to: '/inbox', icon: Inbox, labelKey: 'nav.inbox' },
      { to: '/chat', icon: MessageSquare, labelKey: 'nav.chat' },
    ],
  },
  {
    id: 'work',
    labelKey: 'nav.group.work',
    entries: [
      { to: '/tasks', icon: List, labelKey: 'nav.tasks' },
      { to: '/incoming', icon: ArrowDownToLine, labelKey: 'nav.incoming' },
      { to: '/releases', icon: Package, labelKey: 'nav.releases' },
    ],
  },
  {
    id: 'operation',
    labelKey: 'nav.group.operation',
    entries: [
      { to: '/runners', icon: Server, labelKey: 'nav.runners' },
      { to: '/providers', icon: Plug, labelKey: 'nav.providers' },
      { to: '/sessions', icon: SquareTerminal, labelKey: 'nav.sessions' },
      { to: '/usage', icon: ChartNoAxesColumn, labelKey: 'nav.usage' },
    ],
  },
  {
    id: 'setup',
    labelKey: 'nav.group.setup',
    entries: [
      { to: '/projects', icon: Folder, labelKey: 'nav.projects' },
      { to: '/workflows', icon: Workflow, labelKey: 'nav.workflows' },
      { to: '/decisions', icon: BookMarked, labelKey: 'nav.decisions' },
    ],
  },
]
const groups = computed(() =>
  layout.map(({ id, labelKey, entries }) => ({
    id,
    label: labelKey ? t(labelKey) : undefined,
    entries: entries.map((entry) => ({
      id: entry.to,
      to: localePath(entry.to),
      label: t(entry.labelKey),
      icon: entry.icon,
      active: active(entry.to),
    })),
  })),
)

const counts = computed<Record<string, { count: number; labelKey: string }>>(() => ({
  '/inbox': { count: inboxCount.data.value ?? 0, labelKey: 'nav.inboxCount' },
  '/incoming': { count: incomingCount.data.value ?? 0, labelKey: 'nav.incomingCount' },
}))
</script>

<template>
  <UiSidebar collapsible="offcanvas" role="complementary" :aria-label="t('nav.sidebar')">
    <UiSidebarHeader>
      <div class="flex items-center gap-2 px-2 py-1.5">
        <RotorMark />
        <span class="text-base font-semibold">{{ t('app.name') }}</span>
        <InstanceBadge />
      </div>
    </UiSidebarHeader>
    <UiSidebarContent
      class="md:[&_[data-sidebar=menu-button]]:h-8.5 md:[&_[data-sidebar=menu]]:gap-0 [&_[data-sidebar=group-label]]:font-semibold"
    >
      <CustomSidebarNavigation :label="t('nav.label')" :groups="groups">
        <template #trailing="{ entry }">
          <span
            v-if="counts[entry.id]?.count"
            class="ml-auto inline-flex min-w-6 justify-center rounded-full bg-primary/15 px-2 text-xs leading-5 font-semibold text-primary tabular-nums"
          >
            <span aria-hidden="true">{{ counts[entry.id]!.count }}</span>
            <span class="sr-only">{{
              t(counts[entry.id]!.labelKey, { count: counts[entry.id]!.count }, counts[entry.id]!.count)
            }}</span>
          </span>
        </template>
      </CustomSidebarNavigation>
    </UiSidebarContent>
    <UiSidebarFooter>
      <div class="px-2 pt-1 empty:hidden">
        <LegalLinks :server-version="session.user?.server_version" />
      </div>
      <UserMenu />
    </UiSidebarFooter>
    <CustomSidebarRail :label="t('nav.toggle')" />
  </UiSidebar>
</template>
