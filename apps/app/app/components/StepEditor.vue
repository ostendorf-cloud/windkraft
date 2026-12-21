<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Plus, Trash2 } from '@lucide/vue'
import { checkActions, humanKinds, stepTypes } from '@windkraft/api-client'

// One step of a workflow. Closed it is one row: position, name, key, type and where its outcomes lead.
// Open it shows the key, the name, the fields of its type, the outcomes and the limits. The step never
// changes itself: every change goes up as the new step in the event `update`.
const props = defineProps<{
  item: EditorStep
  index: number
  count: number
  steps: EditorStep[]
  /** Names of the agent profiles. */
  profiles: string[]
  /** Message key per field path inside the step, for example `outcomes[0].to`. */
  errors: Record<string, string>
  open: boolean
}>()
const emit = defineEmits<{
  update: [item: EditorStep]
  move: [direction: -1 | 1]
  remove: []
  toggle: []
}>()

const { t } = useI18n()
const label = useEnumLabel()
const mode = computed(() => outcomeMode(props.item))
const uid = computed(() => props.item.uid)
const name = computed(() => props.item.name || props.item.key)

function patch(changes: Partial<EditorStep>) {
  emit('update', { ...props.item, ...changes })
}
function patchNumbers(changes: Partial<StepNumbers>) {
  patch({ numbers: { ...props.item.numbers, ...changes } })
}
function patchOutcome(row: number, changes: Partial<EditorOutcome>) {
  patch({
    outcomes: props.item.outcomes.map((outcome, position) =>
      position === row ? { ...outcome, ...changes } : outcome,
    ),
  })
}

const typeOptions = computed(() =>
  stepTypes.map((type) => ({ value: type, label: label('workflows.stepType', type) })),
)
const kindOptions = computed(() =>
  humanKinds.map((kind) => ({ value: kind, label: label('human.kind', kind) })),
)
const actionOptions = computed(() =>
  checkActions.map((action) => ({ value: action, label: label('workflows.checkAction', action) })),
)
const profileOptions = computed(() => {
  const names = new Set(props.profiles)
  const current = props.item.agent?.agent_profile
  if (current) names.add(current)
  return [
    { value: '', label: t('workflow.step.chooseProfile') },
    ...[...names].map((item) => ({ value: item, label: item })),
  ]
})

function targetLabel(target: string): string {
  const other = props.steps.find((step) => stepTarget(step.uid) === target)
  if (other) return other.name || other.key
  return isSpecial(target) ? t(`workflow.target.${target}`) : target
}
const targets = computed(() =>
  outcomeTargets(props.steps, props.index).map((target) => ({
    value: target.value,
    label: target.special ? t(`workflow.target.${target.value}`) : target.label,
  })),
)
const summary = computed(() =>
  props.item.outcomes.map((outcome) => `${outcome.key} → ${targetLabel(outcome.to)}`).join(', '),
)

const error = (path: string): string | undefined => props.errors[path]
const hasErrors = computed(() => Object.keys(props.errors).length > 0)
const timeoutPath = computed(() => `${props.item.type}.timeout_seconds`)
</script>

<template>
  <UiCard
    :id="`step-${uid}`"
    class="gap-0 py-0"
    role="group"
    :aria-label="t('workflow.step.label', { number: index + 1, name })"
  >
    <div class="flex flex-wrap items-center gap-2 px-2 py-2">
      <UiButton
        :id="`step-${uid}-toggle`"
        type="button"
        variant="ghost"
        class="h-auto min-h-11 min-w-0 flex-1 justify-start gap-3 px-2 py-2 text-left whitespace-normal"
        :aria-expanded="open"
        :aria-controls="`step-${uid}-body`"
        @click="emit('toggle')"
      >
        <component :is="open ? ChevronDown : ChevronRight" aria-hidden="true" />
        <span class="tabular-nums text-muted-foreground">{{ index + 1 }}</span>
        <span class="flex min-w-0 flex-col items-start gap-0.5">
          <span class="flex flex-wrap items-center gap-2 font-semibold">
            <span class="break-words">{{ name }}</span>
            <span class="font-mono text-xs font-normal text-muted-foreground">{{ item.key }}</span>
            <UiBadge variant="outline">{{ label('workflows.stepType', item.type) }}</UiBadge>
            <UiBadge v-if="hasErrors" variant="destructive">{{ t('workflow.step.hasErrors') }}</UiBadge>
          </span>
          <span class="text-sm font-normal break-words text-muted-foreground">{{ summary }}</span>
        </span>
      </UiButton>
      <div class="flex gap-1">
        <UiButton
          :id="`step-${uid}-up`"
          type="button"
          variant="ghost"
          size="icon-sm"
          :disabled="index === 0"
          :aria-label="t('workflow.step.moveUp', { name })"
          @click="emit('move', -1)"
        >
          <ArrowUp />
        </UiButton>
        <UiButton
          :id="`step-${uid}-down`"
          type="button"
          variant="ghost"
          size="icon-sm"
          :disabled="index === count - 1"
          :aria-label="t('workflow.step.moveDown', { name })"
          @click="emit('move', 1)"
        >
          <ArrowDown />
        </UiButton>
        <UiButton
          type="button"
          variant="ghost"
          size="icon-sm"
          :aria-label="t('workflow.step.remove', { name })"
          @click="emit('remove')"
        >
          <Trash2 />
        </UiButton>
      </div>
    </div>

    <div v-if="open" :id="`step-${uid}-body`" class="flex flex-col gap-4 border-t p-4">
      <div class="grid gap-4 md:grid-cols-2">
        <TextField
          :model-value="item.name"
          :label="t('workflow.step.name')"
          :error="error('name')"
          :maxlength="60"
          required
          @update:model-value="patch({ name: $event })"
        />
        <TextField
          :model-value="item.key"
          :label="t('workflow.step.key')"
          :hint="item.saved ? t('workflow.step.keyFixed') : t('workflow.step.keyHint')"
          :error="error('key')"
          :maxlength="40"
          :disabled="item.saved"
          mono
          required
          @update:model-value="patch({ key: $event })"
        />
      </div>
      <SelectField
        :model-value="item.type"
        :label="t('workflow.step.type')"
        :options="typeOptions"
        :error="error('type')"
        @update:model-value="emit('update', changeType(item, $event as StepType, profiles[0] ?? ''))"
      />

      <template v-if="item.type === 'agent' && item.agent">
        <SelectField
          :model-value="item.agent.agent_profile"
          :label="t('workflow.agent.profile')"
          :options="profileOptions"
          :error="error('agent.agent_profile')"
          required
          @update:model-value="patch({ agent: { ...item.agent, agent_profile: $event } })"
        />
        <TextAreaField
          :model-value="item.agent.prompt"
          :label="t('workflow.agent.prompt')"
          :hint="t('workflow.agent.promptHint')"
          :error="error('agent.prompt')"
          :maxlength="20000"
          :rows="12"
          mono
          count
          required
          @update:model-value="patch({ agent: { ...item.agent, prompt: $event } })"
        />
        <UiField orientation="horizontal">
          <UiSwitch
            :id="`step-${uid}-read-other-repositories`"
            :model-value="item.agent.read_other_repositories"
            @update:model-value="
              patch({ agent: { ...item.agent, read_other_repositories: $event === true } })
            "
          />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-read-other-repositories`">{{
              t('workflow.agent.readOtherRepositories')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.agent.readOtherRepositoriesHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
        <UiField orientation="horizontal">
          <UiSwitch
            :id="`step-${uid}-writes`"
            :model-value="item.agent.writes"
            @update:model-value="patch({ agent: { ...item.agent, writes: $event === true } })"
          />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-writes`">{{ t('workflow.agent.writes') }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.agent.writesHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </template>

      <template v-if="item.type === 'human' && item.human">
        <SelectField
          :model-value="item.human.kind"
          :label="t('workflow.human.kind')"
          :options="kindOptions"
          :error="error('human.kind')"
          @update:model-value="emit('update', changeHumanKind(item, $event as HumanKind))"
        />
        <TextAreaField
          :model-value="item.human.instruction"
          :label="t('workflow.human.instruction')"
          :error="error('human.instruction')"
          :maxlength="2000"
          :rows="3"
          @update:model-value="patch({ human: { ...item.human, instruction: $event } })"
        />
        <UiField v-if="item.human.kind === 'answers'" orientation="horizontal">
          <UiSwitch
            :id="`step-${uid}-skip-questions`"
            :model-value="item.human.skip_without_questions"
            @update:model-value="patch({ human: { ...item.human, skip_without_questions: $event === true } })"
          />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-skip-questions`">{{
              t('workflow.human.skipWithout')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.human.skipWithoutHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </template>

      <template v-if="item.type === 'check' && item.check">
        <SelectField
          :model-value="item.check.action"
          :label="t('workflow.check.action')"
          :options="actionOptions"
          :error="error('check.action')"
          @update:model-value="patch({ check: { action: $event as CheckAction } })"
        />
      </template>

      <TextField
        v-if="item.type === 'agent' || item.type === 'check'"
        :model-value="item.numbers.timeout"
        type="number"
        :label="item.type === 'agent' ? t('workflow.agent.timeout') : t('workflow.check.timeout')"
        :hint="t('workflow.step.emptyDefault')"
        :error="error(timeoutPath)"
        :min="60"
        :max="item.type === 'agent' ? 86400 : 604800"
        @update:model-value="patchNumbers({ timeout: $event })"
      />

      <p v-if="item.type === 'queue'" class="text-sm text-muted-foreground">{{ t('workflow.queue.hint') }}</p>

      <UiFieldSet>
        <UiFieldLegend variant="label">{{ t('workflow.outcome.title') }}</UiFieldLegend>
        <UiFieldDescription>
          {{
            mode.mode === 'free'
              ? t('workflow.outcome.freeHint')
              : mode.mode === 'single'
                ? t('workflow.outcome.singleHint')
                : t('workflow.outcome.fixedHint')
          }}
        </UiFieldDescription>
        <ul class="flex flex-col gap-3">
          <li
            v-for="(outcome, row) in item.outcomes"
            :key="row"
            class="grid items-start gap-3 md:grid-cols-[1fr_1fr_auto]"
          >
            <TextField
              v-if="mode.mode === 'free'"
              :model-value="outcome.key"
              :label="t('workflow.outcome.key')"
              :error="error(`outcomes[${row}].key`)"
              :maxlength="40"
              mono
              @update:model-value="patchOutcome(row, { key: $event })"
            />
            <UiField v-else>
              <UiFieldLabel>{{ t('workflow.outcome.key') }}</UiFieldLabel>
              <p class="flex h-9 items-center font-mono text-sm">{{ outcome.key }}</p>
              <UiFieldError
                :errors="error(`outcomes[${row}].key`) ? [t(error(`outcomes[${row}].key`) ?? '')] : []"
              />
            </UiField>
            <SelectField
              :model-value="outcome.to"
              :label="t('workflow.outcome.target')"
              :options="targets"
              :error="error(`outcomes[${row}].to`)"
              @update:model-value="patchOutcome(row, { to: $event })"
            />
            <UiButton
              v-if="mode.mode === 'free'"
              type="button"
              variant="ghost"
              size="icon"
              class="md:mt-6"
              :disabled="item.outcomes.length <= 1"
              :aria-label="t('workflow.outcome.remove', { key: outcome.key })"
              @click="patch({ outcomes: removeOutcome(item.outcomes, row) })"
            >
              <Trash2 />
            </UiButton>
          </li>
        </ul>
        <UiFieldError :errors="error('outcomes') ? [t(error('outcomes') ?? '')] : []" />
        <div v-if="mode.mode === 'free'">
          <UiButton
            type="button"
            variant="outline"
            size="sm"
            :disabled="item.outcomes.length >= 10"
            @click="patch({ outcomes: addOutcome(item.outcomes) })"
          >
            <Plus />
            {{ t('workflow.outcome.add') }}
          </UiButton>
        </div>
      </UiFieldSet>

      <div class="grid gap-4 md:grid-cols-2">
        <TextField
          :model-value="item.numbers.maxVisits"
          type="number"
          :label="t('workflow.step.maxVisits')"
          :hint="t('workflow.step.maxVisitsHint')"
          :error="error('max_visits')"
          :min="1"
          :max="50"
          @update:model-value="patchNumbers({ maxVisits: $event })"
        />
        <UiField orientation="horizontal" class="md:mt-6">
          <UiSwitch
            :id="`step-${uid}-skip-users`"
            :model-value="item.skipForUserTasks"
            @update:model-value="patch({ skipForUserTasks: $event === true })"
          />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-skip-users`">{{ t('workflow.step.skipForUsers') }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.step.skipForUsersHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </div>
    </div>
  </UiCard>
</template>
