<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'
import { agentTypes, type Schemas } from '@windkraft/api-client'

// Create or edit an agent profile: name, agent type, model and the arguments, one value per row.
const props = defineProps<{ profile?: Schemas['AgentProfile'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function blank(): ProfileValues {
  return {
    name: props.profile?.name ?? '',
    agent_type: props.profile?.agent_type ?? agentTypes[0] ?? 'claude',
    model: props.profile?.model ?? '',
    arguments: [...(props.profile?.arguments ?? [])],
  }
}

const values = ref<ProfileValues>(blank())
const errors = ref<FormErrors>({})
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (isOpen) => {
  if (!isOpen) return
  values.value = blank()
  errors.value = {}
  failure.value = null
})

const typeOptions = agentTypes.map((type) => ({ value: type, label: type }))
const agentType = computed({
  get: () => values.value.agent_type,
  set: (value: string) => {
    values.value.agent_type = value as Schemas['AgentType']
  },
})

function addArgument() {
  if (values.value.arguments.length < 20) values.value.arguments.push('')
}

async function submit() {
  failure.value = null
  errors.value = validateProfile(values.value)
  if (Object.keys(errors.value).length > 0) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const body = profileBody(values.value)
    if (props.profile) {
      await mutations.replaceProfile.mutateAsync({ id: props.profile.id, profile: body })
      notify.success(t('profile.edit.done'))
    } else {
      await mutations.createProfile.mutateAsync(body)
      notify.success(t('profile.create.done'))
    }
    open.value = false
  } catch (error) {
    const result = describeFailure(error)
    errors.value = result.fields
    failure.value = t(result.messageKey)
    dialog.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="dialog"
    v-model:open="open"
    :title="profile ? t('profile.edit.title') : t('profile.create.title')"
    :description="profile ? t('profile.edit.description') : t('profile.create.description')"
    :submit-label="profile ? t('profile.edit.submit') : t('profile.create.submit')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <UiFieldGroup>
      <TextField
        v-model="values.name"
        :label="t('profile.field.name')"
        :hint="t('profile.field.nameHint')"
        :error="errors.name"
        :maxlength="60"
        mono
        required
      />
      <SelectField
        v-model="agentType"
        :label="t('profile.field.type')"
        :options="typeOptions"
        :error="errors.agent_type"
      />
      <TextField
        v-model="values.model"
        :label="t('profile.field.model')"
        :error="errors.model"
        :maxlength="100"
        required
      />
      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('profile.field.arguments') }}</UiFieldLegend>
        <UiFieldDescription>{{ t('profile.field.argumentsHint') }}</UiFieldDescription>
        <ul class="flex flex-col gap-3">
          <li v-for="(_, index) in values.arguments" :key="index" class="flex items-start gap-2">
            <div class="flex-1">
              <TextField
                :model-value="values.arguments[index] ?? ''"
                :label="t('profile.field.argument', { number: index + 1 })"
                :error="errors[`arguments[${index}]`]"
                :maxlength="200"
                mono
                @update:model-value="values.arguments[index] = $event"
              />
            </div>
            <UiButton
              type="button"
              variant="ghost"
              size="icon"
              class="mt-6"
              :aria-label="t('profile.field.removeArgument', { number: index + 1 })"
              @click="values.arguments.splice(index, 1)"
            >
              <Trash2 />
            </UiButton>
          </li>
        </ul>
        <UiFieldError :errors="errors.arguments ? [t(errors.arguments)] : []" />
        <div>
          <UiButton
            type="button"
            variant="outline"
            size="sm"
            :disabled="values.arguments.length >= 20"
            @click="addArgument"
          >
            <Plus />
            {{ t('profile.field.addArgument') }}
          </UiButton>
        </div>
      </UiFieldSet>
    </UiFieldGroup>
  </FormDialog>
</template>
