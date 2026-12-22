<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A release to plan: none, Next, a version of the project or another version typed in. The value
// is the release, empty for none. A typed value that is no version stays as it is: the parent
// checks it. With `apply`, `commit` says when the person has chosen: at once for an option, with
// the button or Enter for a typed version.
const props = withDefaults(
  defineProps<{
    label: string
    versions: string[]
    error?: string
    apply?: boolean
    /** What the empty value stands for. */
    emptyLabel?: string
    /** Hides the label from the eye, for a place that shows one already. */
    hideLabel?: boolean
  }>(),
  { error: undefined, apply: false, emptyLabel: undefined, hideLabel: false },
)
const emit = defineEmits<{ commit: [release: string] }>()
const model = defineModel<string>({ required: true })
const { t } = useI18n()
const id = useId()
const other = 'other'

const known = computed(() => ['', nextRelease, ...props.versions])
const typing = ref(!known.value.includes(model.value) && parseRelease(model.value) === null)
const invalid = ref(false)

const choice = computed({
  get: () => (typing.value ? other : model.value),
  set: (value: string) => {
    invalid.value = false
    typing.value = value === other
    model.value = value === other ? '' : value
    if (value !== other) emit('commit', value)
  },
})

// A version the project does not know yet keeps its own option.
const options = computed(() =>
  model.value && !typing.value && !known.value.includes(model.value)
    ? [...props.versions, model.value]
    : props.versions,
)

function commitTyped() {
  const release = parseRelease(model.value)
  invalid.value = release === null
  if (release === null) return
  typing.value = false
  model.value = release
  emit('commit', release)
}

const message = computed(() => {
  if (props.error) return t(props.error)
  return invalid.value ? t('releases.field.invalid') : undefined
})
</script>

<template>
  <UiField :data-invalid="!!message">
    <UiFieldLabel :for="id" :class="hideLabel ? 'sr-only' : ''">{{ label }}</UiFieldLabel>
    <UiNativeSelect :id="id" v-model="choice">
      <UiNativeSelectOption value="">{{ emptyLabel ?? t('releases.field.none') }}</UiNativeSelectOption>
      <UiNativeSelectOption :value="nextRelease">{{ t('releases.next') }}</UiNativeSelectOption>
      <UiNativeSelectOption v-for="version in options" :key="version" :value="version">
        {{ version }}
      </UiNativeSelectOption>
      <UiNativeSelectOption :value="other">{{ t('releases.field.other') }}</UiNativeSelectOption>
    </UiNativeSelect>
    <div v-if="typing" class="flex flex-wrap items-center gap-2">
      <UiInput
        v-model="model"
        class="w-40"
        :aria-label="t('releases.field.version')"
        :placeholder="t('releases.field.placeholder')"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-invalid="!!message"
        @keydown.enter="apply && ($event.preventDefault(), commitTyped())"
      />
      <UiButton v-if="apply" type="button" variant="outline" size="sm" @click="commitTyped">
        {{ t('releases.field.apply') }}
      </UiButton>
    </div>
    <UiFieldError :errors="[message]" />
  </UiField>
</template>
