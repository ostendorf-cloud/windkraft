<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One line chart as plain SVG. A chart library writes a <style> element at run time, which the policy of
// the app (style-src 'self') forbids, so the chart is drawn here with attributes and classes only.
const props = defineProps<{
  points: ChartPoint[]
  /** The fixed top of the y axis, or `null` to fit the data. */
  top: number | null
  bucketSeconds: number
  color: string
  yLabel: (value: number) => string
  xLabel: (at: number) => string
}>()

const geometry = computed(() => chartGeometry(props.points, props.top, props.bucketSeconds))
const box = chartBox
</script>

<template>
  <svg :viewBox="`0 0 ${box.width} ${box.height}`" class="h-40 w-full" aria-hidden="true" focusable="false">
    <g class="text-xs">
      <template v-for="tick in geometry.yTicks" :key="`y${tick.y}`">
        <line
          :x1="box.left"
          :x2="box.width - box.right"
          :y1="tick.y"
          :y2="tick.y"
          class="stroke-border"
          stroke-width="1"
        />
        <text :x="box.left - 6" :y="tick.y + 4" text-anchor="end" class="fill-muted-foreground">
          {{ yLabel(tick.value) }}
        </text>
      </template>
      <text
        v-for="(tick, i) in geometry.xTicks"
        :key="`x${tick.x}`"
        :x="tick.x"
        :y="box.height - 6"
        :text-anchor="
          i === 0 && geometry.xTicks.length > 1
            ? 'start'
            : i === geometry.xTicks.length - 1 && i > 0
              ? 'end'
              : 'middle'
        "
        class="fill-muted-foreground"
      >
        {{ xLabel(tick.at) }}
      </text>
    </g>
    <path
      :d="geometry.path"
      fill="none"
      :stroke="color"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  </svg>
</template>
