<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

// Asks before a runner is deleted. When work of a task may exist only on the runner, the server
// refuses and names the tasks: the dialog stays open, lists them and asks a second time.
const props = defineProps<{ runner: Schemas['Runner'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()

const atRisk = ref<Schemas['ProblemTask'][]>([])
const failure = ref<string | null>(null)
const busy = ref(false)

async function remove() {
  if (busy.value) return
  failure.value = null
  busy.value = true
  try {
    // Only a person who saw the list discards the work.
    await mutations.deleteRunner.mutateAsync({
      id: props.runner.id,
      discardUnpushed: atRisk.value.length > 0,
    })
    notify.success(t('runner.delete.done'))
    open.value = false
  } catch (error) {
    if (error instanceof ApiError && error.code === 'commits_may_be_lost') {
      atRisk.value = error.problem?.tasks ?? []
    } else {
      failure.value = failureText(error, t)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiAlertDialog v-model:open="open">
    <UiAlertDialogContent class="max-h-dvh overflow-y-auto">
      <UiAlertDialogHeader class="min-w-0">
        <UiAlertDialogTitle class="wrap-anywhere">{{
          t('runner.delete.title', { name: runner.name })
        }}</UiAlertDialogTitle>
        <UiAlertDialogDescription>{{ t('runner.delete.text') }}</UiAlertDialogDescription>
      </UiAlertDialogHeader>
      <div v-if="atRisk.length" role="alert" class="flex min-w-0 flex-col gap-2 text-sm">
        <p class="text-destructive">{{ t('runner.delete.atRisk') }}</p>
        <ul class="flex flex-col gap-1" data-testid="runner-delete-tasks">
          <li v-for="task in atRisk" :key="task.id" class="flex min-w-0 gap-2">
            <span class="shrink-0 tabular-nums text-muted-foreground">#{{ task.number }}</span>
            <span class="min-w-0 wrap-anywhere">{{ task.title }}</span>
          </li>
        </ul>
      </div>
      <UiAlert v-if="failure" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
      </UiAlert>
      <UiAlertDialogFooter>
        <UiAlertDialogCancel>{{ t('dialog.cancel') }}</UiAlertDialogCancel>
        <PendingButton variant="destructive" :pending="busy" @click="remove">
          {{ atRisk.length ? t('runner.delete.anyway') : t('runner.delete.confirm') }}
        </PendingButton>
      </UiAlertDialogFooter>
    </UiAlertDialogContent>
  </UiAlertDialog>
</template>
