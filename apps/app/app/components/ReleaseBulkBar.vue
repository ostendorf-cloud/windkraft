<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What happens with the chosen tasks: set or clear their release. In the task list the person
// chooses a release and applies it. In a published release the bar offers the three decisions.
const props = defineProps<{
  taskIds: string[]
  versions: string[]
  mode: 'set' | 'decide'
}>()
const emit = defineEmits<{ done: [] }>()
const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const target = ref('')
const choosing = ref(false)
const busy = ref(false)
const invalid = computed(() => target.value !== '' && parseRelease(target.value) === null)
const none = computed(() => props.taskIds.length === 0)

async function set(release: string | null) {
  busy.value = true
  try {
    await mutations.setTargetRelease.mutateAsync({ ids: props.taskIds, release })
    const count = props.taskIds.length
    notify.success(t('releases.bar.done', { count }, count))
    choosing.value = false
    emit('done')
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

function setChosen() {
  if (none.value || invalid.value) return
  void set(target.value === '' ? null : parseRelease(target.value))
}
</script>

<template>
  <div
    role="group"
    :aria-label="t('releases.bar.label')"
    class="flex flex-wrap items-end gap-3 rounded-md border p-3"
  >
    <p class="self-center text-sm tabular-nums" role="status">
      {{ t('releases.bar.selected', { count: taskIds.length }, taskIds.length) }}
      <span v-if="taskIds.length >= maxReleaseTasks" class="text-muted-foreground">
        {{ t('releases.bar.limit', { count: maxReleaseTasks }) }}
      </span>
    </p>
    <template v-if="mode === 'decide'">
      <UiButton variant="outline" size="sm" :disabled="none || busy" @click="set(nextRelease)">
        {{ t('releases.bar.toNext') }}
      </UiButton>
      <UiButton
        variant="outline"
        size="sm"
        :disabled="none || busy"
        :aria-expanded="choosing"
        @click="choosing = !choosing"
      >
        {{ t('releases.bar.toVersion') }}
      </UiButton>
      <UiButton variant="outline" size="sm" :disabled="none || busy" @click="set(null)">
        {{ t('releases.bar.takeOut') }}
      </UiButton>
    </template>
    <template v-if="mode === 'set' || choosing">
      <ReleaseField v-model="target" :label="t('releases.bar.release')" :versions="versions" class="w-auto" />
      <UiButton
        size="sm"
        :disabled="none || busy || invalid || (mode === 'decide' && target === '')"
        @click="setChosen"
      >
        {{ target === '' && mode === 'set' ? t('releases.bar.takeOut') : t('releases.bar.set') }}
      </UiButton>
    </template>
  </div>
</template>
