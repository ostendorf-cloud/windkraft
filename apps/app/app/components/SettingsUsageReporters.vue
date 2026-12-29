<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Plus } from '@lucide/vue'

// The computers that report the usage of their sessions outside windkraft: the list, a form to add one
// and the revocation, which asks first. The token of a new one shows once, with the command to run.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const { $settings } = useNuxtApp()
const mutations = useAdminMutations()
const reporters = useUsageReportersQuery()
const status = useViewState(reporters, () => (reporters.data.value ? 1 : 0))

const creating = ref(false)
const busy = ref(false)
const revoking = ref<Schemas['UsageReporter'] | null>(null)
const revokeOpen = computed({
  get: () => revoking.value !== null,
  set: (value: boolean) => {
    if (!value) revoking.value = null
  },
})

// The token is held here until the dialog closes, then it is gone.
const token = ref('')
const tokenOpen = computed({
  get: () => token.value !== '',
  set: (value: boolean) => {
    if (!value) token.value = ''
  },
})
const command = computed(() => `windkraft usage external enable --server ${$settings.api_url}`)

async function revoke() {
  const item = revoking.value
  if (!item) return
  busy.value = true
  try {
    await mutations.revokeUsageReporter.mutateAsync(item.id)
    notify.success(t('settings.reporters.revoked'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard data-testid="settings-usage-reporters">
    <UiCardHeader class="pr-16">
      <h2 class="leading-none font-semibold">{{ t('settings.reporters.title') }}</h2>
      <UiCardDescription>{{ t('settings.reporters.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <ViewState :status="status" :error="reporters.error.value" shape="rows" @retry="reporters.refetch()">
        <template v-if="reporters.data.value">
          <ViewState
            :status="reporters.data.value.length === 0 ? 'empty' : 'content'"
            :empty-text="t('settings.reporters.empty')"
          >
            <ul :aria-label="t('settings.reporters.list')" class="flex flex-col gap-2">
              <li v-for="item in reporters.data.value" :key="item.id" class="min-w-0">
                <ListRow
                  :title="item.name"
                  :line="[
                    t('settings.reporters.account', { account: item.account }),
                    t('settings.reporters.lastReport', {
                      time: item.last_report_at
                        ? format.dateTime(item.last_report_at)
                        : t('settings.reporters.noReport'),
                    }),
                  ]"
                >
                  <template #action>
                    <UiButton
                      variant="outline"
                      size="sm"
                      :aria-label="t('settings.reporters.revokeLabel', { name: item.name })"
                      @click="revoking = item"
                    >
                      {{ t('settings.reporters.revoke') }}
                    </UiButton>
                  </template>
                </ListRow>
              </li>
            </ul>
          </ViewState>
          <div>
            <UiButton @click="creating = true">
              <Plus />
              {{ t('settings.reporters.new') }}
            </UiButton>
          </div>
        </template>
      </ViewState>
    </UiCardContent>
    <UsageReporterDialog v-model:open="creating" @created="token = $event" />
    <TokenDialog
      v-model:open="tokenOpen"
      :token="token"
      :title="t('settings.reporters.create.tokenTitle')"
      :hint="t('settings.reporters.create.tokenHint')"
      :command="command"
    />
    <ConfirmDialog
      v-model:open="revokeOpen"
      :title="t('settings.reporters.revokeTitle', { name: revoking?.name ?? '' })"
      :description="t('settings.reporters.revokeLost')"
      :confirm-label="t('settings.reporters.revoke')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="revoke"
    />
  </UiCard>
</template>
