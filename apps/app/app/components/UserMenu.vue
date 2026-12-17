<script setup lang="ts">
import { ChevronsUpDown, LogOut, Settings } from '@lucide/vue'

// The menu of the person at the bottom of the sidebar: language, theme, settings, sign out.
const { t, locale, locales, setLocale } = useI18n()
const colorMode = useColorMode()
const session = useSessionStore()
const localePath = useLocalePath()
const notify = useNotify()
const push = usePush()

const name = computed(() => session.user?.name ?? session.user?.github_login ?? '')

const language = computed({
  get: () => locale.value,
  set: (code: string) => {
    void setLocale(code as typeof locale.value)
  },
})
const theme = computed({
  get: () => colorMode.preference,
  set: (value: string) => {
    colorMode.preference = value
  },
})

// The notifications follow the language of the person.
watch(locale, () => void push.updateLocale())

async function signOut() {
  try {
    // The subscription goes first, while the session can still delete it.
    await push.forget()
    await session.signOut()
    await navigateTo(localePath('/login'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <UiSidebarMenu>
    <UiSidebarMenuItem>
      <UiDropdownMenu>
        <UiDropdownMenuTrigger as-child>
          <UiSidebarMenuButton size="lg">
            <UiAvatar class="size-8 rounded-md">
              <UiAvatarImage v-if="session.user" :src="session.user.avatar_url" alt="" />
              <UiAvatarFallback class="rounded-md">{{ name.slice(0, 1) }}</UiAvatarFallback>
            </UiAvatar>
            <span class="truncate">{{ name }}</span>
            <span class="sr-only">{{ t('userMenu.label') }}</span>
            <ChevronsUpDown class="ml-auto" />
          </UiSidebarMenuButton>
        </UiDropdownMenuTrigger>
        <UiDropdownMenuContent
          side="top"
          align="start"
          class="w-(--reka-dropdown-menu-trigger-width) min-w-56"
        >
          <UiDropdownMenuSub>
            <UiDropdownMenuSubTrigger>{{ t('preferences.language') }}</UiDropdownMenuSubTrigger>
            <UiDropdownMenuSubContent>
              <UiDropdownMenuRadioGroup v-model="language">
                <UiDropdownMenuRadioItem v-for="item in locales" :key="item.code" :value="item.code">
                  {{ item.name }}
                </UiDropdownMenuRadioItem>
              </UiDropdownMenuRadioGroup>
            </UiDropdownMenuSubContent>
          </UiDropdownMenuSub>
          <UiDropdownMenuSub>
            <UiDropdownMenuSubTrigger>{{ t('preferences.theme') }}</UiDropdownMenuSubTrigger>
            <UiDropdownMenuSubContent>
              <UiDropdownMenuRadioGroup v-model="theme">
                <UiDropdownMenuRadioItem value="system">{{ t('theme.system') }}</UiDropdownMenuRadioItem>
                <UiDropdownMenuRadioItem value="light">{{ t('theme.light') }}</UiDropdownMenuRadioItem>
                <UiDropdownMenuRadioItem value="dark">{{ t('theme.dark') }}</UiDropdownMenuRadioItem>
              </UiDropdownMenuRadioGroup>
            </UiDropdownMenuSubContent>
          </UiDropdownMenuSub>
          <UiDropdownMenuSeparator />
          <PushSetting />
          <UiDropdownMenuSeparator />
          <UiDropdownMenuItem as-child>
            <NuxtLink :to="localePath('/settings')">
              <Settings />
              {{ t('nav.settings') }}
            </NuxtLink>
          </UiDropdownMenuItem>
          <UiDropdownMenuItem @select="signOut">
            <LogOut />
            {{ t('userMenu.signOut') }}
          </UiDropdownMenuItem>
        </UiDropdownMenuContent>
      </UiDropdownMenu>
    </UiSidebarMenuItem>
  </UiSidebarMenu>
</template>
