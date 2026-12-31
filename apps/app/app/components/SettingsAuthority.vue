<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useOrchestratorMutations()
const orchestrator = useOrchestratorQuery()
const status = useViewState(orchestrator, () => (orchestrator.data.value ? 1 : 0))
const busy = defineModel<boolean>('busy', { required: true })
async function setAuthority(key: Schemas['OrchestratorKey'], value: string) {
  busy.value = true
  try {
    await mutations.update.mutateAsync({
      authority: [{ key, mode: value as Schemas['OrchestratorAuthorityMode'] }],
    })
    notify.success(t('orchestrator.settings.saved'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <CustomSettingsCard
    :title="t('orchestrator.settings.authority')"
    :description="t('orchestrator.settings.authorityText')"
  >
    <ViewState
      :status="status"
      :error="orchestrator.error.value"
      shape="form"
      @retry="orchestrator.refetch()"
    >
      <div v-if="orchestrator.data.value" class="flex flex-col gap-6">
        <ul class="flex flex-col divide-y">
          <li v-for="item in orchestrator.data.value.authority" :key="item.key" class="py-2">
            <CustomSettingsRow>
              <span class="min-w-0 flex-1 basis-48 text-sm">{{ label('orchestrator.key', item.key) }}</span>
              <template #control>
                <UiNativeSelect
                  v-if="!item.fixed && item.allowed.length > 1"
                  :model-value="item.mode"
                  :aria-label="label('orchestrator.key', item.key)"
                  :disabled="busy"
                  @update:model-value="setAuthority(item.key, String($event))"
                >
                  <UiNativeSelectOption v-for="value in item.allowed" :key="value" :value="value">
                    {{ label('orchestrator.authority', value) }}
                  </UiNativeSelectOption>
                </UiNativeSelect>
                <span v-else class="text-sm text-muted-foreground">
                  {{ t('orchestrator.settings.fixed', { mode: label('orchestrator.authority', item.mode) }) }}
                </span>
              </template></CustomSettingsRow
            >
          </li>
        </ul>
        <p class="text-sm text-muted-foreground">{{ t('orchestrator.settings.person') }}</p>
      </div>
    </ViewState>
  </CustomSettingsCard>
</template>
