<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { orchestratorModes, type Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useOrchestratorMutations()
const orchestrator = useOrchestratorQuery()
const status = useViewState(orchestrator, () => (orchestrator.data.value ? 1 : 0))
const busy = defineModel<boolean>('busy', { required: true })
const modeOptions = computed(() =>
  orchestratorModes.map((value) => ({ value, label: label('orchestrator.mode', value) })),
)

const mode = computed({
  get: () => orchestrator.data.value?.mode ?? 'off',
  async set(value: string) {
    busy.value = true
    try {
      await mutations.update.mutateAsync({ mode: value as Schemas['OrchestratorMode'] })
      notify.success(t('orchestrator.settings.saved'))
    } catch (error) {
      notify.failure(error)
    } finally {
      busy.value = false
    }
  },
})
</script>

<template>
  <CustomSettingsCard :title="t('orchestrator.name')" :description="t('orchestrator.settings.text')">
    <ViewState
      :status="status"
      :error="orchestrator.error.value"
      shape="form"
      @retry="orchestrator.refetch()"
    >
      <div v-if="orchestrator.data.value" class="flex flex-col gap-6">
        <SelectField
          v-model="mode"
          setting
          :label="t('orchestrator.settings.mode')"
          :hint="t('orchestrator.settings.modeHint')"
          :options="modeOptions"
        />

        <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.receives') }}</p>
        <SettingsOrchestratorModels :orchestrator="orchestrator.data.value" />
      </div>
    </ViewState>
  </CustomSettingsCard>
</template>
