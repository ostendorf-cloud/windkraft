<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  Activity,
  ArrowDownToLine,
  BookMarked,
  ChartColumn,
  Columns3,
  Folder,
  HardDrive,
  Inbox,
  LayoutDashboard,
  ListChecks,
  MessagesSquare,
  Milestone,
  Navigation,
  Plug,
  Server,
  Terminal,
  Workflow,
} from '@lucide/vue'

const { t } = useI18n()
const session = useSessionStore()
const route = useRoute()
const localePath = useLocalePath()
const inboxCount = useInboxCountQuery()
const incomingCount = useIncomingCountQuery()
const orchestrator = useOrchestratorQuery()
const proposals = computed(() => orchestrator.data.value?.open_proposals ?? 0)

const items = [
  { to: '/', icon: LayoutDashboard, labelKey: 'nav.overview' },
  { to: '/chat', icon: MessagesSquare, labelKey: 'nav.chat' },
  { to: '/inbox', icon: Inbox, labelKey: 'nav.inbox' },
  { to: '/incoming', icon: ArrowDownToLine, labelKey: 'nav.incoming' },
  { to: '/orchestrator', icon: Navigation, labelKey: 'nav.orchestrator' },
  { to: '/tasks', icon: ListChecks, labelKey: 'nav.tasks' },
  { to: '/board', icon: Columns3, labelKey: 'nav.board' },
  { to: '/releases', icon: Milestone, labelKey: 'nav.releases' },
  { to: '/sessions', icon: Terminal, labelKey: 'nav.sessions' },
  { to: '/projects', icon: Folder, labelKey: 'nav.projects' },
  { to: '/decisions', icon: BookMarked, labelKey: 'nav.decisions' },
  { to: '/workflows', icon: Workflow, labelKey: 'nav.workflows' },
  { to: '/runners', icon: Server, labelKey: 'nav.runners' },
  { to: '/providers', icon: Plug, labelKey: 'nav.providers' },
  { to: '/hosts', icon: HardDrive, labelKey: 'nav.hosts' },
  { to: '/activity', icon: Activity, labelKey: 'nav.activity' },
  { to: '/usage', icon: ChartColumn, labelKey: 'nav.usage' },
]

// The overview is the root of the locale: it is active on that path only, every other path starts with it.
function active(path: string): boolean {
  if (path === '/') return route.path === localePath('/') || route.path === `${localePath('/')}/`
  return route.path.startsWith(localePath(path))
}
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
    <UiSidebarContent>
      <UiSidebarGroup>
        <UiSidebarGroupContent>
          <nav :aria-label="t('nav.label')">
            <UiSidebarMenu>
              <UiSidebarMenuItem v-for="item in items" :key="item.to">
                <UiSidebarMenuButton class="min-h-9" as-child :is-active="active(item.to)">
                  <NuxtLink :to="localePath(item.to)">
                    <component :is="item.icon" />
                    <span>{{ t(item.labelKey) }}</span>
                  </NuxtLink>
                </UiSidebarMenuButton>
                <UiSidebarMenuBadge
                  v-if="item.to === '/inbox' && (inboxCount.data.value ?? 0) > 0"
                  :aria-label="
                    t('nav.inboxCount', { count: inboxCount.data.value ?? 0 }, inboxCount.data.value ?? 0)
                  "
                >
                  {{ inboxCount.data.value }}
                </UiSidebarMenuBadge>
                <UiSidebarMenuBadge
                  v-if="item.to === '/incoming' && (incomingCount.data.value ?? 0) > 0"
                  :aria-label="
                    t(
                      'nav.incomingCount',
                      { count: incomingCount.data.value ?? 0 },
                      incomingCount.data.value ?? 0,
                    )
                  "
                >
                  {{ incomingCount.data.value }}
                </UiSidebarMenuBadge>
                <UiSidebarMenuBadge
                  v-if="item.to === '/orchestrator' && proposals > 0"
                  :aria-label="t('nav.proposalCount', { count: proposals }, proposals)"
                >
                  {{ proposals }}
                </UiSidebarMenuBadge>
              </UiSidebarMenuItem>
            </UiSidebarMenu>
          </nav>
        </UiSidebarGroupContent>
      </UiSidebarGroup>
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
