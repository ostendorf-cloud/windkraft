<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'

// The list of models of a round: one choice each, added and removed one by one. The errors of a choice come
// with `field[i]` as their prefix, those of the list under `field`.
const props = defineProps<{ field: string; errors: FormErrors }>()
const models = defineModel<ChoiceValues[]>({ required: true })

const { t } = useI18n()
const providers = useProviderAccountsQuery()
const accounts = computed(() => providers.data.value?.items ?? [])
const knownModels = computed(() => providers.data.value?.known_models ?? {})
const thinkingLevels = computed(() => providers.data.value?.thinking_levels ?? {})
const error = computed(() => modelsErrorKey(props.errors[props.field]))

function change(index: number, value: ChoiceValues) {
  models.value = models.value.map((item, i) => (i === index ? value : item))
}
function add() {
  models.value = [...models.value, { provider: 'claude', account: '', model: '', thinking: '' }]
}
function remove(index: number) {
  models.value = models.value.filter((_, i) => i !== index)
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <fieldset
      v-for="(choice, index) in models"
      :key="index"
      class="flex min-w-0 flex-col gap-2 rounded-md border p-3"
    >
      <legend class="px-1 text-sm font-medium">{{ t('opinions.model', { number: index + 1 }) }}</legend>
      <RunChoiceFields
        :model-value="choice"
        :prefix="`${field}[${index}]`"
        :accounts="accounts"
        :known-models="knownModels"
        :thinking-levels="thinkingLevels"
        :errors="errors"
        @update:model-value="change(index, $event)"
      />
      <div>
        <UiButton
          type="button"
          variant="ghost"
          size="sm"
          :aria-label="t('opinions.removeModel', { number: index + 1 })"
          @click="remove(index)"
        >
          <Trash2 />
          {{ t('opinions.remove') }}
        </UiButton>
      </div>
    </fieldset>
    <p v-if="error" role="alert" class="text-sm text-destructive">{{ t(error) }}</p>
    <div>
      <UiButton
        v-if="models.length < maxOpinionModels"
        type="button"
        variant="outline"
        size="sm"
        @click="add"
      >
        <Plus />
        {{ t('opinions.addModel') }}
      </UiButton>
    </div>
  </div>
</template>
