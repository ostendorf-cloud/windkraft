<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, type Schemas } from '@windkraft/api-client'
import { CircleAlert, Pencil, Plus, Trash2 } from '@lucide/vue'

// The rules of a person: one sentence each on how the orchestrator acts, for all projects or for one.
type Rule = Schemas['OrchestratorRule']

const { t } = useI18n()
const notify = useNotify()
const chat = useChatMutations()
const rules = useOrchestratorRulesQuery()
const projects = useProjectListQuery(false)
const id = useId()

const items = computed(() => rules.data.value?.items ?? [])
const failure = ref<string | null>(null)

// A conflict is one of the two bounds of the rules.
function refusal(error: unknown): string {
  return error instanceof ApiError && error.code === 'conflict'
    ? t('orchestrator.settings.rules.conflict')
    : failureText(error, t)
}

async function setEnabled(rule: Rule, enabled: boolean) {
  failure.value = null
  try {
    await chat.changeRule.mutateAsync({ id: rule.id, changes: { enabled } })
  } catch (error) {
    failure.value = refusal(error)
  }
}

const open = ref(false)
const edited = ref<Rule | null>(null)
const text = ref('')
const project = ref('')
const textError = ref<string>()
const dialogFailure = ref<string | null>(null)
const busy = ref(false)
const form = ref<{ focusInvalid: () => void } | null>(null)

const projectOptions = computed(() => {
  const list = [
    { value: '', label: t('orchestrator.settings.rules.allProjects') },
    ...projects.items.value.map((item) => ({ value: item.id, label: item.name })),
  ]
  // An archived project of the rule stays chosen.
  const rule = edited.value
  if (rule?.project_id && !list.some((option) => option.value === rule.project_id))
    list.push({ value: rule.project_id, label: rule.project_name ?? rule.project_id })
  return list
})

function edit(rule: Rule | null) {
  edited.value = rule
  text.value = rule?.text ?? ''
  project.value = rule?.project_id ?? ''
  textError.value = undefined
  dialogFailure.value = null
  open.value = true
}

const dialogTitle = computed(() =>
  edited.value ? t('orchestrator.settings.rules.editTitle') : t('orchestrator.settings.rules.add'),
)

async function submit() {
  textError.value = undefined
  dialogFailure.value = null
  if (text.value.trim() === '') {
    textError.value = 'errors.field.required'
    form.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    const rule = edited.value
    if (rule) {
      await chat.changeRule.mutateAsync({
        id: rule.id,
        changes: {
          text: text.value.trim(),
          ...(project.value ? { project_id: project.value } : { all_projects: true }),
        },
      })
    } else {
      await chat.addRule.mutateAsync({
        text: text.value.trim(),
        project_id: project.value || null,
        enabled: true,
      })
    }
    open.value = false
    notify.success(t('orchestrator.settings.rules.saved'))
  } catch (error) {
    dialogFailure.value = refusal(error)
    textError.value = describeFailure(error).fields.text
  } finally {
    busy.value = false
  }
}

const deleting = ref<Rule | null>(null)
const deleteOpen = computed({
  get: () => deleting.value !== null,
  set: (value: boolean) => {
    if (!value) deleting.value = null
  },
})
async function remove() {
  const rule = deleting.value
  if (!rule) return
  failure.value = null
  try {
    await chat.deleteRule.mutateAsync(rule.id)
    notify.success(t('orchestrator.settings.rules.deleted'))
  } catch (error) {
    failure.value = refusal(error)
  }
}
</script>

<template>
  <section class="flex flex-col gap-3" :aria-labelledby="`${id}-title`">
    <h3 :id="`${id}-title`" class="text-sm font-semibold">{{ t('orchestrator.settings.rules.title') }}</h3>
    <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.rules.text') }}</p>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
    </UiAlert>
    <div v-if="rules.status.value === 'pending'" role="status">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-12" />
    </div>
    <UiAlert
      v-else-if="rules.status.value === 'error' && !rules.data.value"
      variant="destructive"
      role="alert"
    >
      <UiAlertDescription>
        <p>{{ t(describeFailure(rules.error.value).messageKey) }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="rules.refetch()">
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>
    <p v-else-if="items.length === 0" class="text-sm">{{ t('orchestrator.settings.rules.empty') }}</p>
    <ul v-else class="flex flex-col divide-y">
      <li v-for="rule in items" :key="rule.id" class="flex min-w-0 flex-wrap items-center gap-2 py-3">
        <div class="min-w-0 flex-1 basis-48">
          <p :id="`${id}-rule-${rule.id}`" class="text-sm wrap-anywhere">{{ rule.text }}</p>
          <p class="text-xs text-muted-foreground wrap-anywhere">
            {{ rule.project_name ?? t('orchestrator.settings.rules.allProjects') }}
          </p>
        </div>
        <UiSwitch
          :model-value="rule.enabled"
          :aria-label="t('orchestrator.settings.rules.enabled')"
          :aria-describedby="`${id}-rule-${rule.id}`"
          @update:model-value="setEnabled(rule, $event)"
        />
        <UiButton
          variant="ghost"
          size="icon-sm"
          :aria-label="t('orchestrator.settings.rules.edit')"
          :aria-describedby="`${id}-rule-${rule.id}`"
          @click="edit(rule)"
        >
          <Pencil />
        </UiButton>
        <UiButton
          variant="ghost"
          size="icon-sm"
          :aria-label="t('orchestrator.settings.rules.delete')"
          :aria-describedby="`${id}-rule-${rule.id}`"
          @click="deleting = rule"
        >
          <Trash2 />
        </UiButton>
      </li>
    </ul>
    <div>
      <UiButton variant="outline" size="sm" @click="edit(null)">
        <Plus />
        {{ t('orchestrator.settings.rules.add') }}
      </UiButton>
    </div>
    <FormDialog
      ref="form"
      v-model:open="open"
      :title="dialogTitle"
      :description="t('orchestrator.settings.rules.text')"
      :submit-label="t('orchestrator.settings.rules.save')"
      :busy="busy"
      :failure="dialogFailure"
      @submit="submit"
    >
      <TextAreaField
        v-model="text"
        :label="t('orchestrator.settings.rules.rule')"
        :hint="t('orchestrator.settings.rules.ruleHint')"
        :error="textError"
        :maxlength="500"
        :rows="3"
        required
        count
      />
      <SelectField
        v-model="project"
        :label="t('orchestrator.settings.rules.project')"
        :options="projectOptions"
      />
    </FormDialog>
    <ConfirmDialog
      v-model:open="deleteOpen"
      :title="t('orchestrator.settings.rules.deleteTitle')"
      :description="deleting?.text ?? ''"
      :confirm-label="t('orchestrator.settings.rules.delete')"
      :cancel-label="t('dialog.cancel')"
      @confirm="remove"
    />
  </section>
</template>
