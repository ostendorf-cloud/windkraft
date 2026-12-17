<script setup lang="ts">
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/vue'
import { checkActions, humanKinds, stepTypes, type Schemas } from '@windkraft/api-client'

// One step of a workflow: key, name, type, the fields of its type, its outcomes and its limits.
// The step changes in place. A change of the type or of the kind of a human step goes up as a
// new step, because the outcomes start again.
const props = defineProps<{
  item: EditorStep
  index: number
  count: number
  steps: EditorStep[]
  /** Names of the agent profiles. */
  profiles: string[]
  /** Message key per field path inside the step, for example `outcomes[0].to`. */
  errors: Record<string, string>
}>()
const emit = defineEmits<{
  move: [direction: -1 | 1]
  remove: []
  replace: [item: EditorStep]
  rename: [key: string]
}>()

const { t } = useI18n()
const label = useEnumLabel()
const step = computed(() => props.item.step)
const mode = computed(() => outcomeMode(step.value))
const uid = computed(() => props.item.uid)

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
  const current = step.value.agent?.agent_profile
  if (current) names.add(current)
  return [
    { value: '', label: t('workflow.step.chooseProfile') },
    ...[...names].map((name) => ({ value: name, label: name })),
  ]
})
const targets = computed(() =>
  outcomeTargets(props.steps, props.index).map((target) => ({
    value: target.value,
    label: target.special ? t(`workflow.target.${target.value}`) : target.label,
  })),
)

// Numbers are typed as text and read back as numbers.
function numberModel(read: () => number | null | undefined, write: (value: number | null) => void) {
  return computed({
    get: () => (read() === null || read() === undefined ? '' : String(read())),
    set: (value: string) => write(value.trim() === '' ? null : Number(value)),
  })
}
const agentTimeout = numberModel(
  () => step.value.agent?.timeout_seconds,
  (value) => {
    if (step.value.agent && value !== null) step.value.agent.timeout_seconds = value
  },
)
const checkTimeout = numberModel(
  () => step.value.check?.timeout_seconds,
  (value) => {
    if (step.value.check && value !== null) step.value.check.timeout_seconds = value
  },
)
const maxVisits = numberModel(
  () => step.value.max_visits,
  (value) => {
    step.value.max_visits = value
  },
)

const keyModel = computed({
  get: () => step.value.key,
  set: (value: string) => emit('rename', value),
})
const typeModel = computed({
  get: () => step.value.type,
  set: (value: string) => {
    if (value !== step.value.type)
      emit('replace', changeType(props.item, value as StepType, props.profiles[0] ?? ''))
  },
})
const kindModel = computed({
  get: () => step.value.human?.kind ?? 'approval',
  set: (value: string) => emit('replace', changeHumanKind(props.item, value as Schemas['HumanKind'])),
})
const instruction = computed({
  get: () => step.value.human?.instruction ?? '',
  set: (value: string) => {
    if (step.value.human) step.value.human.instruction = value
  },
})
const prompt = computed({
  get: () => step.value.agent?.prompt ?? '',
  set: (value: string) => {
    if (step.value.agent) step.value.agent.prompt = value
  },
})
const profile = computed({
  get: () => step.value.agent?.agent_profile ?? '',
  set: (value: string) => {
    if (step.value.agent) step.value.agent.agent_profile = value
  },
})
const action = computed({
  get: () => step.value.check?.action ?? 'wait_for_ci',
  set: (value: string) => {
    if (step.value.check) step.value.check.action = value as Schemas['CheckAction']
  },
})
const skipWithout = computed({
  get: () => step.value.human?.skip_without_questions ?? false,
  set: (value: boolean) => {
    if (step.value.human) step.value.human.skip_without_questions = value
  },
})
const skipForUsers = computed({
  get: () => step.value.skip_for_user_tasks ?? false,
  set: (value: boolean) => {
    step.value.skip_for_user_tasks = value
  },
})

function error(path: string): string | undefined {
  return props.errors[path]
}
const name = computed(() => step.value.name || step.value.key)
</script>

<template>
  <UiCard
    :id="`step-${uid}`"
    class="gap-4 py-4"
    role="group"
    :aria-label="t('workflow.step.label', { number: index + 1, name })"
  >
    <UiCardHeader class="px-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 class="flex items-center gap-2 leading-none font-semibold">
          <span class="text-muted-foreground tabular-nums">{{ index + 1 }}</span>
          <span class="break-words">{{ name }}</span>
          <UiBadge variant="outline">{{ label('workflows.stepType', step.type) }}</UiBadge>
        </h2>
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
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4 px-4">
      <div class="grid gap-4 md:grid-cols-2">
        <TextField
          v-model="step.name"
          :label="t('workflow.step.name')"
          :error="error('name')"
          :maxlength="60"
          required
        />
        <TextField
          v-model="keyModel"
          :label="t('workflow.step.key')"
          :hint="item.saved ? t('workflow.step.keyFixed') : t('workflow.step.keyHint')"
          :error="error('key')"
          :maxlength="40"
          :disabled="item.saved"
          mono
          required
        />
      </div>
      <SelectField
        v-model="typeModel"
        :label="t('workflow.step.type')"
        :options="typeOptions"
        :error="error('type')"
      />

      <template v-if="step.type === 'agent'">
        <SelectField
          v-model="profile"
          :label="t('workflow.agent.profile')"
          :options="profileOptions"
          :error="error('agent.agent_profile')"
          required
        />
        <TextAreaField
          v-model="prompt"
          :label="t('workflow.agent.prompt')"
          :hint="t('workflow.agent.promptHint')"
          :error="error('agent.prompt')"
          :maxlength="20000"
          :rows="12"
          mono
          count
        />
        <TextField
          v-model="agentTimeout"
          type="number"
          :label="t('workflow.agent.timeout')"
          :error="error('agent.timeout_seconds')"
          :min="60"
          :max="86400"
        />
      </template>

      <template v-if="step.type === 'human'">
        <SelectField
          v-model="kindModel"
          :label="t('workflow.human.kind')"
          :options="kindOptions"
          :error="error('human.kind')"
        />
        <TextAreaField
          v-model="instruction"
          :label="t('workflow.human.instruction')"
          :error="error('human.instruction')"
          :maxlength="2000"
          :rows="3"
        />
        <UiField v-if="step.human?.kind === 'answers'" orientation="horizontal">
          <UiSwitch :id="`step-${uid}-skip-questions`" v-model="skipWithout" />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-skip-questions`">{{
              t('workflow.human.skipWithout')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.human.skipWithoutHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </template>

      <template v-if="step.type === 'check'">
        <SelectField
          v-model="action"
          :label="t('workflow.check.action')"
          :options="actionOptions"
          :error="error('check.action')"
        />
        <TextField
          v-model="checkTimeout"
          type="number"
          :label="t('workflow.check.timeout')"
          :error="error('check.timeout_seconds')"
          :min="60"
          :max="604800"
        />
      </template>

      <p v-if="step.type === 'queue'" class="text-sm text-muted-foreground">{{ t('workflow.queue.hint') }}</p>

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
            v-for="(outcome, row) in step.outcomes"
            :key="row"
            class="grid items-start gap-3 md:grid-cols-[1fr_1fr_auto]"
          >
            <TextField
              v-if="mode.mode === 'free'"
              v-model="outcome.key"
              :label="t('workflow.outcome.key')"
              :error="error(`outcomes[${row}].key`)"
              :maxlength="40"
              mono
            />
            <UiField v-else>
              <UiFieldLabel>{{ t('workflow.outcome.key') }}</UiFieldLabel>
              <p class="flex h-9 items-center font-mono text-sm">{{ outcome.key }}</p>
              <UiFieldError
                :errors="error(`outcomes[${row}].key`) ? [t(error(`outcomes[${row}].key`) ?? '')] : []"
              />
            </UiField>
            <SelectField
              v-model="outcome.to"
              :label="t('workflow.outcome.target')"
              :options="targets"
              :error="error(`outcomes[${row}].to`)"
            />
            <UiButton
              v-if="mode.mode === 'free'"
              type="button"
              variant="ghost"
              size="icon"
              class="md:mt-6"
              :disabled="step.outcomes.length <= 1"
              :aria-label="t('workflow.outcome.remove', { key: outcome.key })"
              @click="step.outcomes = removeOutcome(step.outcomes, row)"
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
            :disabled="step.outcomes.length >= 10"
            @click="step.outcomes = addOutcome(step.outcomes)"
          >
            <Plus />
            {{ t('workflow.outcome.add') }}
          </UiButton>
        </div>
      </UiFieldSet>

      <div class="grid gap-4 md:grid-cols-2">
        <TextField
          v-model="maxVisits"
          type="number"
          :label="t('workflow.step.maxVisits')"
          :hint="t('workflow.step.maxVisitsHint')"
          :error="error('max_visits')"
          :min="1"
          :max="50"
        />
        <UiField orientation="horizontal" class="md:mt-6">
          <UiSwitch :id="`step-${uid}-skip-users`" v-model="skipForUsers" />
          <UiFieldContent>
            <UiFieldLabel :for="`step-${uid}-skip-users`">{{ t('workflow.step.skipForUsers') }}</UiFieldLabel>
            <UiFieldDescription>{{ t('workflow.step.skipForUsersHint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </div>
    </UiCardContent>
  </UiCard>
</template>
