<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronDown } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What a run started with: the size of its brief, the plugins it loaded and the skills it used. The names
// come from repositories and are shown as plain text.
const props = defineProps<{ run: Schemas['Run'] }>()

const { t } = useI18n()
const format = useFormat()
const view = computed(() => runContextView(props.run))
const open = ref(false)

const summary = computed(() => {
  const v = view.value
  if (!v) return ''
  const brief =
    v.briefBytes === null
      ? t('session.context.briefUnknown')
      : t('session.context.brief', { size: format.bytes(v.briefBytes) })
  const plugins =
    v.plugins === null
      ? t('session.context.pluginsUnknown')
      : t('session.context.pluginCount', v.plugins.length)
  const skills =
    v.skills === null ? t('session.context.skillsUnknown') : t('session.context.skillCount', v.skills.length)
  return [brief, plugins, skills].join(' · ')
})

const lists = computed(() =>
  [
    { key: 'plugins', names: view.value?.plugins ?? [] },
    { key: 'skills', names: view.value?.skills ?? [] },
  ].filter((list) => list.names.length > 0),
)
</script>

<template>
  <div v-if="view" class="min-w-0 text-sm text-muted-foreground" data-testid="run-context">
    <p v-if="lists.length === 0">{{ summary }}</p>
    <UiCollapsible v-else v-model:open="open">
      <UiCollapsibleTrigger as-child>
        <UiButton
          variant="ghost"
          size="sm"
          class="h-auto max-w-full justify-start px-0 text-left whitespace-normal"
        >
          <span class="min-w-0">{{ summary }}</span>
          <ChevronDown class="size-4" :class="open ? 'rotate-180' : ''" aria-hidden="true" />
        </UiButton>
      </UiCollapsibleTrigger>
      <UiCollapsibleContent class="flex min-w-0 flex-col gap-2">
        <div v-for="list in lists" :key="list.key" class="min-w-0">
          <p class="font-medium">{{ t(`session.context.${list.key}`) }}</p>
          <ul>
            <li v-for="name in list.names" :key="name" class="wrap-anywhere">{{ name }}</li>
          </ul>
        </div>
      </UiCollapsibleContent>
    </UiCollapsible>
  </div>
</template>
