<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, type Schemas } from '@windkraft/api-client'
import { CircleAlert, Download, ListPlus, Plus } from '@lucide/vue'

// The rules of a person: one sentence each on how the orchestrator acts, for all projects or for one.
type Rule = Schemas['OrchestratorRule']

const { t } = useI18n()
const notify = useNotify()
const chat = useChatMutations()
const rules = useOrchestratorRulesQuery()
const status = useViewState(rules, () => (rules.data.value ? 1 : 0))
const projects = useProjectListQuery(false)
const id = useId()

const items = computed(() => rules.data.value?.items ?? [])
const failure = ref<string | null>(null)
const importOpen = ref(false)
const exportOpen = ref(false)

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

const deleting = ref<Rule | null>(null)
const deleteOpen = computed({
  get: () => deleting.value !== null,
  set: (value: boolean) => {
    if (!value) deleting.value = null
  },
})
const remember = useOpener(() => open.value || deleteOpen.value || importOpen.value || exportOpen.value)
function openDialog(dialog: 'import' | 'export', button: HTMLElement) {
  remember(button)
  if (dialog === 'import') importOpen.value = true
  else exportOpen.value = true
}
function askDelete(rule: Rule, button: HTMLElement) {
  remember(button)
  deleting.value = rule
}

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

function edit(rule: Rule | null, button: HTMLElement) {
  remember(button)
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
    <ViewState :status="status" :error="rules.error.value" shape="rows" @retry="rules.refetch()">
      <ViewState
        :status="items.length === 0 ? 'empty' : 'content'"
        :empty-text="t('orchestrator.settings.rules.empty')"
      >
        <ul class="flex flex-col gap-2">
          <li v-for="rule in items" :key="rule.id" class="min-w-0">
            <ListRow
              :title="rule.text"
              :title-id="`${id}-rule-${rule.id}`"
              :line="[rule.project_name ?? t('orchestrator.settings.rules.allProjects')]"
            >
              <template #control>
                <UiSwitch
                  :model-value="rule.enabled"
                  :aria-label="t('orchestrator.settings.rules.enabled')"
                  :aria-describedby="`${id}-rule-${rule.id}`"
                  @update:model-value="setEnabled(rule, $event)"
                />
              </template>
              <template #menu>
                <RowMenu v-slot="{ choose }" :name="rule.text" :aria-describedby="`${id}-rule-${rule.id}`">
                  <UiDropdownMenuItem @select="choose((button) => edit(rule, button))">
                    {{ t('orchestrator.settings.rules.edit') }}
                  </UiDropdownMenuItem>
                  <UiDropdownMenuItem
                    variant="destructive"
                    @select="choose((button) => askDelete(rule, button))"
                  >
                    {{ t('orchestrator.settings.rules.delete') }}
                  </UiDropdownMenuItem>
                </RowMenu>
              </template>
            </ListRow>
          </li>
        </ul>
      </ViewState>
    </ViewState>
    <div class="flex flex-wrap gap-2">
      <UiButton variant="outline" size="sm" @click="edit(null, $event.currentTarget as HTMLElement)">
        <Plus />
        {{ t('orchestrator.settings.rules.add') }}
      </UiButton>
      <UiButton
        variant="outline"
        size="sm"
        @click="openDialog('import', $event.currentTarget as HTMLElement)"
      >
        <ListPlus />
        {{ t('orchestrator.settings.rules.import.open') }}
      </UiButton>
      <UiButton
        v-if="items.some((rule) => rule.enabled)"
        variant="outline"
        size="sm"
        @click="openDialog('export', $event.currentTarget as HTMLElement)"
      >
        <Download />
        {{ t('orchestrator.settings.rules.export.open') }}
      </UiButton>
    </div>
    <SettingsOrchestratorRulesImport v-model:open="importOpen" />
    <SettingsOrchestratorRulesExport v-model:open="exportOpen" />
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
