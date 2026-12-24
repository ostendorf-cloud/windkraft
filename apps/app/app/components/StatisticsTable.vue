<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A table of the view "Results". Each number above 0 can link to the tasks behind it. At phone width a row
// stacks: the name first, then each value under the name of its column.
defineProps<{
  caption: string
  nameHeader: string
  columns: string[]
  rows: StatisticsRow[]
}>()

const { t } = useI18n()
</script>

<template>
  <UiTable class="max-sm:block">
    <UiTableCaption class="max-sm:block">{{ caption }}</UiTableCaption>
    <UiTableHeader class="max-sm:sr-only">
      <UiTableRow>
        <UiTableHead class="whitespace-normal">{{ nameHeader }}</UiTableHead>
        <UiTableHead v-for="column in columns" :key="column" class="text-right whitespace-normal">
          {{ column }}
        </UiTableHead>
      </UiTableRow>
    </UiTableHeader>
    <UiTableBody class="max-sm:block">
      <UiTableRow
        v-for="row in rows"
        :key="row.id"
        class="max-sm:block max-sm:py-2"
        :class="row.total ? 'font-semibold' : undefined"
      >
        <UiTableCell class="font-medium whitespace-normal wrap-anywhere max-sm:block">
          {{ row.name }}
          <span v-if="row.note" class="block text-xs font-normal text-muted-foreground">{{ row.note }}</span>
        </UiTableCell>
        <UiTableCell
          v-for="(cell, i) in row.cells"
          :key="columns[i]"
          class="text-right align-top whitespace-normal tabular-nums max-sm:flex max-sm:justify-between max-sm:gap-4 max-sm:py-1"
        >
          <span class="text-left font-normal text-muted-foreground sm:hidden" aria-hidden="true">{{
            columns[i]
          }}</span>
          <span class="min-w-0">
            <NuxtLink
              v-if="cell.to"
              :to="cell.to"
              class="text-primary underline underline-offset-4"
              :aria-label="
                t('activity.results.showTasks', { value: cell.text, column: columns[i], row: row.name })
              "
              >{{ cell.text }}</NuxtLink
            >
            <template v-else>{{ cell.text }}</template>
            <span v-if="cell.note" class="block text-xs font-normal text-muted-foreground">{{
              cell.note
            }}</span>
            <span v-if="cell.detail" class="block text-xs font-normal text-muted-foreground">{{
              cell.detail
            }}</span>
          </span>
        </UiTableCell>
      </UiTableRow>
    </UiTableBody>
  </UiTable>
</template>
