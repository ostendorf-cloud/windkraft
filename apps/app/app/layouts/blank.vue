<script setup lang="ts">
// A page without a sidebar: language and theme sit at the top right.
const { t } = useI18n()
useFocusMainHeading()
</script>

<template>
  <div class="min-h-dvh">
    <SkipLink />
    <header class="flex items-center justify-between p-4">
      <span class="font-semibold">{{ t('app.name') }}</span>
      <BaseMenu :label="t('preferences.label')" direction="down" align="end">
        <template #trigger>
          <Icon name="lucide:languages" aria-hidden="true" />
        </template>
        <div class="p-2">
          <PreferenceControls />
        </div>
      </BaseMenu>
    </header>
    <main id="main" tabindex="-1" class="mx-auto w-full max-w-md p-4 outline-none md:pt-24">
      <slot />
    </main>
  </div>
</template>
