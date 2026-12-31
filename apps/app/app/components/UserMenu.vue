<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { settingsLabels } from '#ui/settings'
import { ChevronsUpDown, LogOut, Monitor, Moon, Settings, Sun, User } from '@lucide/vue'

// The menu of the person at the bottom of the sidebar: language, theme, settings, sign out.
const { t, locale } = useI18n()
const { languages, language, mode } = useAppearance()
const modeIcons = { light: Sun, dark: Moon, system: Monitor }
const session = useSessionStore()
const localePath = useLocalePath()
const notify = useNotify()
const push = usePush()

const name = computed(() => session.user?.name ?? session.user?.github_login ?? '')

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
                <UiDropdownMenuRadioItem v-for="item in languages" :key="item.code" :value="item.code">
                  <LocaleFlag :code="item.code" />
                  {{ item.name }}
                </UiDropdownMenuRadioItem>
              </UiDropdownMenuRadioGroup>
            </UiDropdownMenuSubContent>
          </UiDropdownMenuSub>
          <UiDropdownMenuSub>
            <UiDropdownMenuSubTrigger>{{ t('preferences.theme') }}</UiDropdownMenuSubTrigger>
            <UiDropdownMenuSubContent>
              <UiDropdownMenuRadioGroup v-model="mode">
                <UiDropdownMenuRadioItem v-for="value in colorModes" :key="value" :value="value">
                  <component :is="modeIcons[value]" aria-hidden="true" />
                  {{ t(`theme.${value}`) }}
                </UiDropdownMenuRadioItem>
              </UiDropdownMenuRadioGroup>
            </UiDropdownMenuSubContent>
          </UiDropdownMenuSub>
          <UiDropdownMenuSeparator />
          <PushSetting />
          <UiDropdownMenuSeparator />
          <UiDropdownMenuItem as-child>
            <NuxtLink :to="localePath('/account')"><User />{{ settingsLabels[locale].account }}</NuxtLink>
          </UiDropdownMenuItem>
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
