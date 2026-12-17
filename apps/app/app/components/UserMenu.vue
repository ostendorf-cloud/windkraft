<script setup lang="ts">
const { t } = useI18n()
const session = useSessionStore()
const localePath = useLocalePath()

const name = computed(() => session.user?.name ?? session.user?.github_login ?? '')
const failed = ref(false)
const busy = ref(false)

async function signOut() {
  failed.value = false
  busy.value = true
  try {
    await session.signOut()
    await navigateTo(localePath('/login'))
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseMenu :label="t('userMenu.label')">
    <template #trigger>
      <img
        v-if="session.user"
        :src="session.user.avatar_url"
        alt=""
        class="size-6 rounded-full"
        referrerpolicy="no-referrer"
      />
      <span class="truncate">{{ name }}</span>
    </template>
    <template #default="{ close }">
      <div class="flex flex-col gap-3 p-2">
        <PreferenceControls />
        <BaseLinkButton :to="localePath('/settings')" variant="ghost" @click="close()">
          <Icon name="lucide:settings" aria-hidden="true" />
          {{ t('nav.settings') }}
        </BaseLinkButton>
        <BaseButton variant="ghost" :disabled="busy" @click="signOut">
          <Icon name="lucide:log-out" aria-hidden="true" />
          {{ t('userMenu.signOut') }}
        </BaseButton>
        <p v-if="failed" role="alert" class="text-sm text-destructive">{{ t('userMenu.signOutFailed') }}</p>
      </div>
    </template>
  </BaseMenu>
</template>
