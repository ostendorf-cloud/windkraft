<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Language and colour mode, in full. The account menu in the sidebar has the same two choices as a
// quick access.
const { t } = useI18n()
const { languages, language, mode } = useAppearance()
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.appearance.title') }}</h2>
      <UiCardDescription>{{ t('settings.appearance.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-6">
      <fieldset class="flex flex-col gap-3">
        <legend class="mb-1 text-sm font-medium">{{ t('preferences.language') }}</legend>
        <UiRadioGroup v-model="language" class="gap-3">
          <div v-for="item in languages" :key="item.code" class="flex items-center gap-2">
            <UiRadioGroupItem :id="`language-${item.code}`" :value="item.code" />
            <UiLabel :for="`language-${item.code}`" class="gap-2 font-normal">
              <LocaleFlag :code="item.code" />
              {{ item.name }}
            </UiLabel>
          </div>
        </UiRadioGroup>
      </fieldset>
      <fieldset class="flex flex-col gap-3">
        <legend class="mb-1 text-sm font-medium">{{ t('preferences.theme') }}</legend>
        <UiRadioGroup v-model="mode" class="gap-3">
          <div v-for="value in colorModes" :key="value" class="flex items-center gap-2">
            <UiRadioGroupItem :id="`color-mode-${value}`" :value="value" />
            <UiLabel :for="`color-mode-${value}`" class="font-normal">{{ t(`theme.${value}`) }}</UiLabel>
          </div>
        </UiRadioGroup>
      </fieldset>
    </UiCardContent>
  </UiCard>
</template>
