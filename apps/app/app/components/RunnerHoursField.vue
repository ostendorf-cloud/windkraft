<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'

// The hours in which a runner takes work: a switch, the windows and their time zone.
const hours = defineModel<HoursValues>({ required: true })
defineProps<{ errors: FormErrors }>()

const { t, locale } = useI18n()
const id = useId()

function add() {
  hours.value.windows.push(newWindow())
}

function remove(index: number) {
  hours.value.windows.splice(index, 1)
}
</script>

<template>
  <UiFieldSet class="min-w-0">
    <UiFieldLegend variant="label">{{ t('runner.hours.title') }}</UiFieldLegend>
    <UiField orientation="horizontal">
      <UiSwitch :id="`${id}-on`" v-model="hours.on" />
      <UiFieldLabel :for="`${id}-on`">{{ t('runner.hours.switch') }}</UiFieldLabel>
    </UiField>
    <template v-if="hours.on">
      <UiFieldDescription>{{ t('runner.hours.hint') }}</UiFieldDescription>
      <ul class="flex flex-col gap-4">
        <li
          v-for="(window, index) in hours.windows"
          :key="index"
          class="flex min-w-0 flex-col gap-3 rounded-md border p-3"
          data-testid="runner-hours-window"
        >
          <UiField :data-invalid="!!errors[`hours.windows[${index}].days`]">
            <UiFieldLabel :id="`${id}-days-${index}`">{{ t('runner.hours.days') }}</UiFieldLabel>
            <UiToggleGroup
              v-model="window.days"
              type="multiple"
              variant="outline"
              :spacing="1"
              class="w-full flex-wrap"
              :aria-labelledby="`${id}-days-${index}`"
            >
              <UiToggleGroupItem
                v-for="day in weekDays"
                :key="day"
                :value="day"
                :aria-invalid="!!errors[`hours.windows[${index}].days`]"
                >{{ dayName(day, locale) }}</UiToggleGroupItem
              >
            </UiToggleGroup>
            <UiFieldError
              :errors="
                errors[`hours.windows[${index}].days`] ? [t(errors[`hours.windows[${index}].days`]!)] : []
              "
            />
          </UiField>
          <div class="flex flex-wrap items-end gap-3">
            <UiField
              v-for="end in ['from', 'to'] as const"
              :key="end"
              class="w-36"
              :data-invalid="!!errors[`hours.windows[${index}].${end}`]"
            >
              <UiFieldLabel :for="`${id}-${end}-${index}`">{{ t(`runner.hours.${end}`) }}</UiFieldLabel>
              <UiInput
                :id="`${id}-${end}-${index}`"
                v-model="window[end]"
                type="time"
                :aria-invalid="!!errors[`hours.windows[${index}].${end}`]"
              />
              <UiFieldError
                :errors="
                  errors[`hours.windows[${index}].${end}`]
                    ? [t(errors[`hours.windows[${index}].${end}`]!)]
                    : []
                "
              />
            </UiField>
            <UiButton
              type="button"
              variant="ghost"
              size="icon"
              class="ml-auto"
              :disabled="hours.windows.length === 1"
              :aria-label="t('runner.hours.remove', { number: index + 1 })"
              @click="remove(index)"
            >
              <Trash2 />
            </UiButton>
          </div>
        </li>
      </ul>
      <UiFieldError :errors="errors['hours.windows'] ? [t(errors['hours.windows']!)] : []" />
      <div>
        <UiButton
          type="button"
          variant="outline"
          size="sm"
          :disabled="hours.windows.length >= maxWindows"
          @click="add"
        >
          <Plus />
          {{ t('runner.hours.add') }}
        </UiButton>
      </div>
      <TextField
        v-model="hours.timeZone"
        :label="t('runner.hours.zone')"
        :hint="t('runner.hours.zoneHint')"
        :error="errors['hours.time_zone']"
        :maxlength="64"
        required
      />
    </template>
  </UiFieldSet>
</template>
