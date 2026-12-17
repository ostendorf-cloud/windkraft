<script setup lang="ts">
const { t } = useI18n()

const items = [
  { to: '/inbox', icon: 'lucide:inbox', labelKey: 'nav.inbox' },
  { to: '/tasks', icon: 'lucide:list-checks', labelKey: 'nav.tasks' },
  { to: '/board', icon: 'lucide:columns-3', labelKey: 'nav.board' },
  { to: '/sessions', icon: 'lucide:terminal', labelKey: 'nav.sessions' },
  { to: '/projects', icon: 'lucide:folder', labelKey: 'nav.projects' },
  { to: '/workflows', icon: 'lucide:workflow', labelKey: 'nav.workflows' },
  { to: '/runners', icon: 'lucide:server', labelKey: 'nav.runners' },
]
</script>

<template>
  <div class="flex h-full flex-col gap-4 p-3">
    <div class="px-2 py-2 text-lg font-semibold">{{ t('app.name') }}</div>
    <nav :aria-label="t('nav.label')" class="flex-1">
      <ul class="flex flex-col gap-1">
        <li v-for="item in items" :key="item.to">
          <NuxtLinkLocale
            :to="item.to"
            class="flex min-h-11 items-center gap-3 rounded-control px-3 text-sm hover:bg-muted aria-[current=page]:bg-muted aria-[current=page]:font-medium md:min-h-10"
          >
            <Icon :name="item.icon" class="size-5 shrink-0" aria-hidden="true" />
            {{ t(item.labelKey) }}
          </NuxtLinkLocale>
        </li>
      </ul>
    </nav>
    <UserMenu />
  </div>
</template>
