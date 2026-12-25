<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Ellipsis } from '@lucide/vue'

// The menu of a row or a card: what one can do with the item besides its one button.
defineOptions({ inheritAttrs: false })
/** The name of the item, for the label of the button. */
defineProps<{ name: string }>()

const { t } = useI18n()

// A choice that opens a dialog takes effect after the menu closed: the focus trap of the menu would take
// the focus from the dialog.
const menuButton = useTemplateRef<{ $el: HTMLElement }>('menuButton')
let chosen: (() => void) | null = null
function choose(action: (button: HTMLElement) => void) {
  chosen = () => action(menuButton.value!.$el)
}
function closed() {
  const action = chosen
  chosen = null
  if (action) setTimeout(action)
}
</script>

<template>
  <UiDropdownMenu>
    <UiDropdownMenuTrigger as-child>
      <UiButton
        ref="menuButton"
        v-bind="$attrs"
        type="button"
        variant="ghost"
        size="icon"
        :aria-label="t('row.actions', { name })"
      >
        <Ellipsis />
      </UiButton>
    </UiDropdownMenuTrigger>
    <UiDropdownMenuContent align="end" class="max-w-64" @close-auto-focus="closed">
      <slot :choose="choose" />
    </UiDropdownMenuContent>
  </UiDropdownMenu>
</template>
