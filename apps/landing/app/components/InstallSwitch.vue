<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { defaultWay, installCommands, installWays } from '../../shared/install'

// A select for the way to run windkraft and the command of that way, with a copy button. The
// choice is shared with the setup section further down.
const { t } = useI18n()
const { way, chooseWay } = useInstallWay()
const names = {
  helm: 'install.helm',
  runner: 'install.runner',
  brew: 'install.brew',
  local: 'install.local',
} as const
const selected = computed({ get: () => way.value, set: (value: string) => chooseWay(value) })
const id = useId()

// The prerendered select takes a choice before the page is hydrated. That change reaches no
// listener, and hydration sets the select back to the state. So the choice is read before and
// applied after mount: a state that differs during hydration would not match the HTML.
const nuxtApp = useNuxtApp()
let early: string | undefined
onBeforeMount(() => {
  if (!nuxtApp.isHydrating) return
  const select = document.getElementById(id)
  if (select instanceof HTMLSelectElement && select.value !== defaultWay) early = select.value
})
onMounted(() => {
  if (early) chooseWay(early)
})
</script>

<template>
  <div
    class="mx-auto flex w-full max-w-2xl flex-col overflow-hidden rounded-xl border bg-card text-left shadow-sm"
  >
    <div class="flex items-center gap-3 border-b bg-muted/60 py-1.5 pr-1.5 pl-3">
      <label :for="id" class="sr-only">{{ t('install.label') }}</label>
      <UiNativeSelect :id="id" v-model="selected" class="w-auto">
        <UiNativeSelectOption v-for="item in installWays" :key="item" :value="item">
          {{ t(names[item]) }}
        </UiNativeSelectOption>
      </UiNativeSelect>
      <span class="ml-auto"><CopyButton :text="installCommands[way]" /></span>
    </div>
    <pre
      class="overflow-x-auto p-4 font-mono text-sm leading-relaxed"
      tabindex="0"
    ><code>{{ installCommands[way] }}</code></pre>
  </div>
</template>
