<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'

// The GitHub login of the runner hosts: what is stored without its secrets, a form to change it,
// and clearing and deleting, which ask first and name the hosts.
const { t } = useI18n()
const notify = useNotify()
const mutations = useAdminMutations()
const login = useRunnerLoginQuery()
const { query: hostsQuery, items: allHosts } = useAllHostsQuery()
const hostsState = computed(() => hostsRead(hostsQuery.status.value, hostsQuery.hasNextPage.value))

// The server answers 409 while it has no master key.
const off = computed(() => login.error.value instanceof ApiError && login.error.value.code === 'conflict')
const affected = computed(() => loginHosts(allHosts.value))
const names = computed(() => affected.value.map((h) => h.name).join(', '))

const editing = ref(false)
const deleting = ref(false)
type LoginField = (typeof loginFields)[number]
const clearing = ref<LoginField | null>(null)
const clearOpen = computed({
  get: () => clearing.value !== null,
  set: (value: boolean) => {
    if (!value) clearing.value = null
  },
})

// Opening a dialog again is the retry of a failed read.
watch(
  () => editing.value || deleting.value || clearing.value !== null,
  (opened) => {
    if (opened && hostsState.value === 'failed') void hostsQuery.refetch()
  },
)

/** The text of a dialog that asks first. It never says that no host is affected before it knows. */
function question(some: string, none: string): string {
  if (hostsState.value !== 'ready') return t(`settings.runnerLogin.hostsUnknown.${hostsState.value}`)
  return affected.value.length > 0 ? t(some, { hosts: names.value }) : t(none)
}

const anyStored = computed(() => {
  const stored = login.data.value
  return !!stored && loginFields.some((field) => loginHas(stored, field))
})

async function clear(field: LoginField) {
  try {
    await mutations.updateRunnerLogin({ clear: [field] })
    notify.success(t('settings.runnerLogin.cleared'))
  } catch (error) {
    notify.failure(error)
  }
}

async function remove() {
  try {
    await mutations.deleteRunnerLogin.mutateAsync()
    notify.success(t('settings.runnerLogin.deleted'))
  } catch (error) {
    notify.failure(error)
  }
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    notify.success(t('host.key.copied'))
  } catch {
    notify.error(t('host.key.copyFailed'))
  }
}
</script>

<template>
  <UiCard data-testid="runner-login">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.runnerLogin.title') }}</h2>
      <UiCardDescription>{{ t('settings.runnerLogin.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <UiAlert v-if="off" role="note" data-testid="runner-login-off">
        <UiAlertTitle>{{ t('hosts.off.title') }}</UiAlertTitle>
        <UiAlertDescription>{{ t('hosts.off.text') }}</UiAlertDescription>
      </UiAlert>
      <div v-else-if="login.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-16" />
      </div>
      <UiAlert v-else-if="!login.data.value" variant="destructive" role="alert">
        <UiAlertDescription>
          <p>{{ t(describeFailure(login.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="login.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <template v-else>
        <p class="text-sm text-muted-foreground">{{ t('settings.runnerLogin.tokenAdvice') }}</p>
        <ul class="flex flex-col divide-y">
          <li
            v-for="field in loginFields"
            :key="field"
            class="flex flex-wrap items-start justify-between gap-3 py-3"
            :data-testid="`login-${field}`"
          >
            <div class="min-w-0 flex-1">
              <p class="text-sm font-medium">{{ t(`settings.runnerLogin.field.${field}`) }}</p>
              <div class="text-sm wrap-anywhere text-muted-foreground">
                <template v-if="!loginHas(login.data.value, field)">
                  {{ t('settings.runnerLogin.notStored') }}
                </template>
                <template v-else-if="field === 'gh_token'">{{ t('settings.runnerLogin.stored') }}</template>
                <template v-else-if="field === 'signing_key'">
                  <code class="block font-mono">{{ login.data.value.signing_public_key }}</code>
                  <span class="mt-1 block">{{ t('settings.runnerLogin.signingHint') }}</span>
                  <UiButton
                    variant="outline"
                    size="sm"
                    class="mt-2"
                    @click="copy(login.data.value.signing_public_key ?? '')"
                  >
                    {{ t('host.key.copyKey') }}
                  </UiButton>
                </template>
                <template v-else>{{ login.data.value[field] }}</template>
              </div>
            </div>
            <UiButton
              v-if="loginHas(login.data.value, field)"
              variant="outline"
              size="sm"
              :aria-label="
                t('settings.runnerLogin.clearLabel', { field: t(`settings.runnerLogin.field.${field}`) })
              "
              @click="clearing = field"
            >
              {{ t('settings.runnerLogin.clear') }}
            </UiButton>
          </li>
          <li class="py-3">
            <p class="text-sm font-medium">{{ t('settings.runnerLogin.plugins') }}</p>
            <div class="text-sm wrap-anywhere text-muted-foreground">
              <template v-if="login.data.value.plugins.length === 0">
                {{ t('settings.runnerLogin.noPlugins') }}
              </template>
              <ul v-else>
                <li v-for="plugin in login.data.value.plugins" :key="plugin.plugin">{{ plugin.plugin }}</li>
              </ul>
            </div>
          </li>
        </ul>
        <div class="flex flex-wrap gap-2">
          <UiButton @click="editing = true">{{ t('settings.runnerLogin.change') }}</UiButton>
          <UiButton v-if="anyStored" variant="outline" @click="deleting = true">{{
            t('settings.runnerLogin.delete')
          }}</UiButton>
        </div>
      </template>
    </UiCardContent>
    <RunnerLoginDialog
      v-if="login.data.value"
      v-model:open="editing"
      :stored="login.data.value"
      :hosts="affected"
      :hosts-state="hostsState"
    />
    <ConfirmDialog
      v-model:open="clearOpen"
      :title="
        t('settings.runnerLogin.clearTitle', {
          field: clearing ? t(`settings.runnerLogin.field.${clearing}`) : '',
        })
      "
      :description="question('settings.runnerLogin.clearText', 'settings.runnerLogin.clearNoHosts')"
      :busy="hostsState !== 'ready'"
      :confirm-label="t('settings.runnerLogin.clear')"
      :cancel-label="t('dialog.cancel')"
      @confirm="clearing && clear(clearing)"
    />
    <ConfirmDialog
      v-model:open="deleting"
      :title="t('settings.runnerLogin.deleteTitle')"
      :description="question('settings.runnerLogin.deleteText', 'settings.runnerLogin.deleteNoHosts')"
      :busy="hostsState !== 'ready'"
      :confirm-label="t('settings.runnerLogin.delete')"
      :cancel-label="t('dialog.cancel')"
      @confirm="remove"
    />
  </UiCard>
</template>
