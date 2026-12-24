<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The search of the task list, the board and the decisions. The words live in the URL.
defineProps<{ label?: string; placeholder?: string }>()
const { t } = useI18n()
const { text, type, commit, clear } = useTaskSearch()
const id = useId()
</script>

<template>
  <div class="flex w-full flex-col gap-1.5 sm:w-64">
    <UiLabel :for="id" class="text-muted-foreground">{{ label ?? t('search.label') }}</UiLabel>
    <UiInput
      :id="id"
      type="search"
      :model-value="text"
      :maxlength="maxSearchLength"
      :placeholder="placeholder ?? t('search.placeholder')"
      autocomplete="off"
      enterkeyhint="search"
      @update:model-value="type(String($event ?? ''))"
      @keydown.enter="commit()"
      @keydown.esc.prevent="clear()"
    />
  </div>
</template>
