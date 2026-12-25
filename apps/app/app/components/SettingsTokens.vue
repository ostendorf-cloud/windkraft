<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Plus } from '@lucide/vue'

// The personal API tokens of the signed-in person: the list, a form to create one and the
// revocation, which asks first. A new token shows once and is gone when its dialog closes.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const tokens = useApiTokensQuery()
const status = useViewState(tokens, () => (tokens.data.value ? 1 : 0))

const creating = ref(false)
const busy = ref(false)
const revoking = ref<Schemas['ApiToken'] | null>(null)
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

function expires(item: Schemas['ApiToken']): string {
  if (!item.expires_at) return t('settings.tokens.never')
  const text = format.dateTime(item.expires_at)
  return new Date(item.expires_at).getTime() <= Date.now()
    ? `${t('settings.tokens.expired')} (${text})`
    : text
}

async function revoke() {
  const item = revoking.value
  if (!item) return
  busy.value = true
  try {
    await mutations.deleteApiToken.mutateAsync(item.id)
    notify.success(t('settings.tokens.revoked'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.tokens.title') }}</h2>
      <UiCardDescription>{{ t('settings.tokens.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <ViewState :status="status" :error="tokens.error.value" shape="rows" @retry="tokens.refetch()">
        <template v-if="tokens.data.value">
          <ViewState
            :status="tokens.data.value.length === 0 ? 'empty' : 'content'"
            :empty-text="t('settings.tokens.empty')"
          >
            <ul :aria-label="t('settings.tokens.list')" class="flex flex-col divide-y">
              <li
                v-for="item in tokens.data.value"
                :key="item.id"
                class="flex flex-wrap items-center justify-between gap-3 py-3"
              >
                <div class="min-w-0">
                  <p class="truncate font-medium">{{ item.name }}</p>
                  <dl class="mt-1 grid grid-cols-[auto_1fr] gap-x-3 text-sm text-muted-foreground">
                    <dt>{{ t('settings.tokens.created') }}</dt>
                    <dd>{{ format.dateTime(item.created_at) }}</dd>
                    <dt>{{ t('settings.tokens.expires') }}</dt>
                    <dd>{{ expires(item) }}</dd>
                    <dt>{{ t('settings.tokens.lastUsed') }}</dt>
                    <dd>
                      {{
                        item.last_used_at
                          ? format.dateTime(item.last_used_at)
                          : t('settings.tokens.neverUsed')
                      }}
                    </dd>
                  </dl>
                </div>
                <UiButton
                  variant="outline"
                  size="sm"
                  :aria-label="t('settings.tokens.revokeLabel', { name: item.name })"
                  @click="revoking = item"
                >
                  {{ t('settings.tokens.revoke') }}
                </UiButton>
              </li>
            </ul>
          </ViewState>
          <div>
            <UiButton @click="creating = true">
              <Plus />
              {{ t('settings.tokens.new') }}
            </UiButton>
          </div>
        </template>
      </ViewState>
    </UiCardContent>
    <ApiTokenDialog v-model:open="creating" @created="token = $event" />
    <TokenDialog
      v-model:open="tokenOpen"
      :token="token"
      :title="t('settings.tokens.create.tokenTitle')"
      :hint="t('settings.tokens.create.tokenHint')"
    />
    <ConfirmDialog
      v-model:open="revokeOpen"
      :title="t('settings.tokens.revokeTitle', { name: revoking?.name ?? '' })"
      :description="t('settings.tokens.revokeLost')"
      :confirm-label="t('settings.tokens.revoke')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="revoke"
    />
  </UiCard>
</template>
