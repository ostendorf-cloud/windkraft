<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The actions of `Task.actions`, and only those. `respond` has its own form. Cancel asks first
// and names what is lost. Move and rebind ask for the step or the runner.
const props = defineProps<{
  task: Schemas['Task']
  workflow: Pick<Schemas['Workflow'], 'steps'> | undefined
  /** `handy` are the few that stand below the task, `more` are the others. */
  group: 'handy' | 'more'
}>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()
const runners = useRunnerListQuery()

const handy: readonly Schemas['TaskAction'][] = ['retry', 'activate', 'reopen', 'defer']
const has = (action: Schemas['TaskAction']) =>
  props.task.actions.includes(action) && handy.includes(action) === (props.group === 'handy')

type Dialog = 'move' | 'rebind' | 'cancel' | 'pass_on' | 'hold' | null
const reason = ref('')
const dialog = ref<Dialog>(null)
const open = computed({
  get: () => dialog.value !== null,
  set: (value: boolean) => {
    if (!value) dialog.value = null
  },
})
const step = ref('')
const runner = ref('')
const failure = ref<string | null>(null)
const busy = ref(false)
const cancelReason = ref<Schemas['CancelReason'] | ''>('')

watch(dialog, (next) => {
  failure.value = null
  if (next === 'move') step.value = props.task.step_key ?? props.workflow?.steps[0]?.key ?? ''
  if (next === 'rebind') runner.value = ''
  if (next === 'pass_on') reason.value = ''
  if (next === 'cancel') cancelReason.value = ''
})

async function run(action: () => Promise<unknown>, done: string, closeDialog: boolean) {
  if (busy.value) return
  failure.value = null
  busy.value = true
  try {
    await action()
    if (closeDialog) dialog.value = null
    notify.success(done)
  } catch (error) {
    // The input stays. The dialog shows the message, a plain button shows a toast.
    if (closeDialog) failure.value = failureText(error, t)
    else notify.failure(error)
  } finally {
    busy.value = false
  }
}

const id = computed(() => props.task.id)
const defer = () => run(() => mutations.defer.mutateAsync(id.value), t('task.action.deferred'), false)
const activate = () => run(() => mutations.activate.mutateAsync(id.value), t('task.action.activated'), false)
const retry = () => run(() => mutations.retry.mutateAsync(id.value), t('task.action.retried'), false)
const passOn = () =>
  run(
    () => mutations.passOn.mutateAsync({ id: id.value, reason: reason.value.trim() }),
    t('task.action.passedOn'),
    true,
  )
const endHold = () => run(() => mutations.endHold.mutateAsync(id.value), t('task.action.holdEnded'), false)
const move = () =>
  run(() => mutations.move.mutateAsync({ id: id.value, step_key: step.value }), t('task.action.moved'), true)
const rebind = () =>
  run(
    () =>
      mutations.rebind.mutateAsync({ id: id.value, runner_id: runner.value === '' ? null : runner.value }),
    t('task.action.rebound'),
    true,
  )
// A held task has this button next to the tasks it waits for.
const startAnyway = () =>
  run(() => mutations.startAnyway.mutateAsync(id.value), t('dependencies.startedAnyway'), false)
// Nothing is lost, so it asks no question.
const reopen = () => run(() => mutations.reopen.mutateAsync(id.value), t('task.action.reopened'), false)
// The dialog closes by itself. A failure shows as a toast, there is no input to keep.
const cancel = () => {
  const why = cancelReason.value || undefined
  return run(
    () => mutations.cancel.mutateAsync({ id: id.value, reason: why }),
    t('task.action.canceled'),
    false,
  )
}
</script>

<template>
  <div :class="group === 'handy' ? 'contents' : 'flex flex-wrap gap-2 empty:hidden'">
    <UiButton v-if="has('pass_on')" variant="outline" size="sm" @click="dialog = 'pass_on'">
      {{ t('task.action.passOn') }}
    </UiButton>
    <UiButton v-if="has('hold')" variant="outline" size="sm" @click="dialog = 'hold'">
      {{ t('task.action.hold') }}
    </UiButton>
    <PendingButton v-if="has('end_hold')" variant="outline" size="sm" :pending="busy" @click="endHold">
      {{ t('task.action.endHold') }}
    </PendingButton>
    <PendingButton v-if="has('activate')" variant="outline" size="sm" :pending="busy" @click="activate">
      {{ t('task.action.activate') }}
    </PendingButton>
    <PendingButton v-if="has('reopen')" variant="outline" size="sm" :pending="busy" @click="reopen">
      {{ t('task.action.reopen') }}
    </PendingButton>
    <PendingButton
      v-if="has('start_anyway') && task.state !== 'active'"
      variant="outline"
      size="sm"
      :pending="busy"
      @click="startAnyway"
    >
      {{ t('task.action.startAnyway') }}
    </PendingButton>
    <PendingButton v-if="has('retry')" variant="outline" size="sm" :pending="busy" @click="retry">
      {{ t('task.action.retry') }}
    </PendingButton>
    <UiButton v-if="has('move')" variant="outline" size="sm" @click="dialog = 'move'">
      {{ t('task.action.move') }}
    </UiButton>
    <UiButton v-if="has('rebind')" variant="outline" size="sm" @click="dialog = 'rebind'">
      {{ t('task.action.rebind') }}
    </UiButton>
    <PendingButton
      v-if="has('defer')"
      variant="ghost"
      size="sm"
      class="text-muted-foreground"
      :pending="busy"
      @click="defer"
    >
      {{ t('task.action.defer') }}
    </PendingButton>
    <UiButton v-if="has('cancel')" variant="outline" size="sm" @click="dialog = 'cancel'">
      {{ t('task.action.cancel') }}
    </UiButton>

    <HoldDialog v-if="dialog === 'hold'" :task="task" @close="dialog = null" />

    <UiDialog :open="dialog === 'pass_on'" @update:open="open = $event">
      <CustomDialogContent :close-label="t('dialog.close')">
        <UiDialogHeader>
          <UiDialogTitle>{{ t('task.action.passOn') }}</UiDialogTitle>
          <UiDialogDescription>{{ t('task.action.passOnHint') }}</UiDialogDescription>
        </UiDialogHeader>
        <p v-if="failure" role="alert" class="wrap-anywhere text-destructive">{{ failure }}</p>
        <UiField>
          <UiFieldLabel for="pass-on-reason">{{ t('task.action.reason') }}</UiFieldLabel>
          <UiInput id="pass-on-reason" v-model="reason" maxlength="500" required />
        </UiField>
        <CustomDialogFooter :close-label="t('dialog.cancel')">
          <PendingButton :pending="busy" :disabled="!reason.trim()" @click="passOn">
            {{ t('task.action.passOn') }}
          </PendingButton>
        </CustomDialogFooter>
      </CustomDialogContent>
    </UiDialog>

    <UiDialog :open="dialog === 'move' || dialog === 'rebind'" @update:open="open = $event">
      <CustomDialogContent :close-label="t('dialog.close')">
        <UiDialogHeader>
          <UiDialogTitle>{{
            dialog === 'rebind' ? t('task.rebind.title') : t('task.move.title')
          }}</UiDialogTitle>
          <UiDialogDescription>
            {{ dialog === 'rebind' ? t('task.rebind.description') : t('task.move.description') }}
          </UiDialogDescription>
        </UiDialogHeader>
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <UiField v-if="dialog === 'move'">
          <UiFieldLabel for="move-step">{{ t('task.move.step') }}</UiFieldLabel>
          <UiNativeSelect id="move-step" v-model="step" class="w-full">
            <UiNativeSelectOption v-for="item in workflow?.steps ?? []" :key="item.key" :value="item.key">
              {{ item.name }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </UiField>
        <UiField v-if="dialog === 'rebind'">
          <UiFieldLabel for="rebind-runner">{{ t('task.rebind.runner') }}</UiFieldLabel>
          <UiNativeSelect id="rebind-runner" v-model="runner" class="w-full">
            <UiNativeSelectOption value="">{{ t('task.rebind.automatic') }}</UiNativeSelectOption>
            <UiNativeSelectOption v-for="item in runners.items.value" :key="item.id" :value="item.id">
              {{ item.name }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </UiField>
        <CustomDialogFooter :close-label="t('dialog.cancel')">
          <PendingButton :pending="busy" @click="dialog === 'rebind' ? rebind() : move()">
            {{ dialog === 'rebind' ? t('task.rebind.submit') : t('task.move.submit') }}
          </PendingButton>
        </CustomDialogFooter>
      </CustomDialogContent>
    </UiDialog>

    <UiAlertDialog :open="dialog === 'cancel'" @update:open="open = $event">
      <UiAlertDialogContent>
        <UiAlertDialogHeader>
          <UiAlertDialogTitle>{{ t('task.cancel.title', { number: task.number }) }}</UiAlertDialogTitle>
          <UiAlertDialogDescription>{{ t('task.cancel.lost') }}</UiAlertDialogDescription>
        </UiAlertDialogHeader>
        <CancelReasonField
          v-if="task.created_by === 'agent'"
          v-model="cancelReason"
          :label="t('task.cancel.reason')"
        />
        <UiAlertDialogFooter>
          <UiAlertDialogCancel>{{ t('task.cancel.keep') }}</UiAlertDialogCancel>
          <UiAlertDialogAction as-child>
            <PendingButton variant="destructive" :pending="busy" @click="cancel">{{
              t('task.cancel.confirm')
            }}</PendingButton>
          </UiAlertDialogAction>
        </UiAlertDialogFooter>
      </UiAlertDialogContent>
    </UiAlertDialog>
  </div>
</template>
