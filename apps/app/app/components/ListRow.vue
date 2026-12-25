<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'

// The one form of an item in a list: title, one line below, badges and time at the end (under the text
// on a phone), one button, the rest in a menu. Without anything to press, the whole row is the link.
const props = withDefaults(
  defineProps<{
    title: string
    /** In front of the title: the number of a task, shown as `#<n>`, or a text as written. */
    number?: number | string
    /** The parts of the line below the title. Empty ones are left out. */
    line?: (string | null | undefined | false)[]
    /** Cuts the line after three rows: only for one that ends with free text of a person or an agent. */
    clamp?: boolean
    time?: string
    to?: RouteLocationRaw
    selected?: boolean
    /** The id of the title, for a control that it describes. */
    titleId?: string
  }>(),
  {
    number: undefined,
    line: undefined,
    time: undefined,
    to: undefined,
    selected: undefined,
    titleId: undefined,
  },
)

const slots = useSlots()
const link = resolveComponent('NuxtLink')
const parts = computed(() => (props.line ?? []).filter((part): part is string => !!part))

// A link must not hold controls. A function: slots are not reactive, so each render asks again.
const wholeRow = () =>
  props.to !== undefined && !slots.control && !slots.action && !slots.menu && !slots.details
const hasEnd = () => !!(slots.badges || props.time || slots.control || slots.action || slots.menu)
const mark = computed(() => (typeof props.number === 'number' ? `#${props.number}` : props.number))
const current = computed(() => (props.selected ? 'true' : undefined))
</script>

<template>
  <UiItem as-child variant="outline" size="sm" class="data-[selected=true]:bg-accent">
    <component
      :is="wholeRow() ? link : 'div'"
      :to="wholeRow() ? to : undefined"
      :data-selected="selected"
      :aria-current="wholeRow() ? current : undefined"
    >
      <UiItemMedia v-if="$slots.media" class="w-5">
        <slot name="media" />
      </UiItemMedia>
      <UiItemContent class="min-w-0 basis-48">
        <UiItemTitle :id="titleId" class="w-full min-w-0 items-start">
          <component
            :is="to !== undefined && !wholeRow() ? link : 'span'"
            :to="wholeRow() ? undefined : to"
            :aria-current="to !== undefined && !wholeRow() ? current : undefined"
            class="flex min-w-0 items-start gap-2"
            :class="to !== undefined && !wholeRow() ? 'underline underline-offset-4' : ''"
          >
            <span v-if="number !== undefined" class="shrink-0 tabular-nums text-muted-foreground">{{
              mark
            }}</span>{{ ' ' }}
            <span class="min-w-0 wrap-anywhere">{{ title }}</span>
          </component>
        </UiItemTitle>
        <UiItemDescription
          v-if="parts.length || $slots.line"
          class="wrap-anywhere"
          :class="clamp ? 'line-clamp-3' : 'line-clamp-none'"
        >
          <slot name="line">
            <template v-for="(part, index) in parts" :key="index">
              <template v-if="index > 0">{{ ' · ' }}</template>
              <span>{{ part }}</span>
            </template>
          </slot>
        </UiItemDescription>
        <slot name="details" />
      </UiItemContent>
      <!-- Below `sm` the end takes its own row and starts where the text starts. -->
      <UiItemActions
        v-if="hasEnd()"
        class="max-w-full flex-wrap justify-end empty:hidden max-sm:w-full max-sm:justify-start"
        :class="$slots.media ? 'max-sm:pl-7.5' : ''"
      >
        <slot name="badges" />
        <span v-if="time" class="text-sm text-muted-foreground">{{ time }}</span>
        <slot name="control" />
        <slot name="action" />
        <slot name="menu" />
      </UiItemActions>
    </component>
  </UiItem>
</template>
