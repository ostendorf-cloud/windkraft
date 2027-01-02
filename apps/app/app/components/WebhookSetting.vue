<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy } from '@lucide/vue'
import { ApiError } from '@windkraft/api-client'

// The webhook of the signed-in person: the address, the switch, the latest delivery, a new secret and
// the deletion. A secret shows once, right after it was made, and is gone when the person dismisses it.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const query = useWebhookQuery()
const status = useViewState(query, () => (query.data.value !== undefined ? 1 : 0))
const mutations = useWebhookMutations()

const url = ref('')
const enabled = ref(true)
const busy = ref(false)
// The switch saves by itself, so its change needs no button.
const switching = ref(false)
const secret = ref<string | null>(null)
const urlError = ref<string | null>(null)
const confirmingDelete = ref(false)

const view = computed(() => webhookView(query.data.value, secret.value))

// The form follows what the server holds, until the person edits it.
watch(
  () => query.data.value,
  (hook, before) => {
    // A refetch while the person edits keeps what they typed.
    const untouched = !before || (url.value === before.url && enabled.value === before.enabled)
    if (hook && untouched) {
      url.value = hook.url
      enabled.value = hook.enabled
    }
  },
  { immediate: true },
)

const dirty = computed(
  () => !query.data.value || url.value !== query.data.value.url || enabled.value !== query.data.value.enabled,
)

async function saveSwitch() {
  if (!query.data.value) return
  switching.value = true
  await nextTick()
  await save()
  switching.value = false
}

async function save() {
  if (busy.value || !dirty.value) return
  const problem = webhookUrlProblem(url.value)
  urlError.value = problem ? t(`settings.notifications.webhook.problem.${problem}`) : null
  if (problem) return
  busy.value = true
  try {
    const created = await mutations.save({ url: url.value.trim(), enabled: enabled.value })
    if (created) secret.value = created
    notify.success(t('settings.notifications.webhook.saved'))
  } catch (error) {
    if (error instanceof ApiError && error.code === 'validation_failed') {
      urlError.value = t('settings.notifications.webhook.problem.refused')
    } else notify.failure(error)
  } finally {
    busy.value = false
  }
}

async function rotate() {
  if (busy.value) return
  busy.value = true
  try {
    secret.value = await mutations.rotate()
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

async function remove() {
  if (busy.value) return
  busy.value = true
  try {
    await mutations.remove.mutateAsync()
    secret.value = null
    url.value = ''
    enabled.value = true
    notify.success(t('settings.notifications.webhook.deleted'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(secret.value ?? '')
    notify.success(t('settings.notifications.webhook.copied'))
  } catch {
    notify.error(t('settings.notifications.webhook.copyFailed'))
  }
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <h3 class="font-medium">{{ t('settings.notifications.webhook.title') }}</h3>
    <p class="text-sm text-muted-foreground">{{ t('settings.notifications.webhook.text') }}</p>
    <ViewState :status="status" :error="query.error.value" shape="form" :count="1" @retry="query.refetch()">
      <form class="flex flex-col gap-4" novalidate @submit.prevent="save">
        <UiAlert v-if="view.secret" role="status" data-testid="webhook-secret">
          <UiAlertDescription class="flex flex-col gap-2">
            <p>{{ t('settings.notifications.webhook.secretOnce') }}</p>
            <div class="flex flex-wrap gap-2">
              <UiInput
                :model-value="view.secret"
                readonly
                class="grow basis-60 font-mono"
                :aria-label="t('settings.notifications.webhook.secret')"
                @focus="($event.target as HTMLInputElement).select()"
              />
              <UiButton type="button" variant="outline" @click="copy">
                <Copy />
                {{ t('settings.notifications.webhook.copy') }}
              </UiButton>
              <UiButton type="button" variant="outline" @click="secret = null">{{
                t('settings.notifications.webhook.dismiss')
              }}</UiButton>
            </div>
          </UiAlertDescription>
        </UiAlert>
        <UiField class="max-w-[720px]">
          <UiFieldLabel for="webhook-url">{{ t('settings.notifications.webhook.url') }}</UiFieldLabel>
          <UiInput
            id="webhook-url"
            v-model="url"
            :disabled="busy"
            type="url"
            inputmode="url"
            autocomplete="off"
            :aria-invalid="urlError ? true : undefined"
            @blur="query.data.value && save()"
          />
          <p v-if="urlError" class="text-sm text-destructive" role="alert">{{ urlError }}</p>
          <p v-else class="text-sm text-muted-foreground">
            {{ t('settings.notifications.webhook.urlHint') }}
          </p>
        </UiField>
        <UiField orientation="horizontal" class="w-auto">
          <UiSwitch
            id="webhook-enabled"
            v-model="enabled"
            :disabled="busy"
            @update:model-value="saveSwitch"
          />
          <UiFieldLabel for="webhook-enabled">{{ t('settings.notifications.webhook.enabled') }}</UiFieldLabel>
        </UiField>
        <p v-if="view.state === 'saved'" class="text-sm" role="status" data-testid="webhook-delivery">
          <span class="font-medium">{{ t('settings.notifications.webhook.latest') }}</span>
          {{ ' ' }}
          <template v-if="view.delivery === 'none'">{{ t('settings.notifications.webhook.none') }}</template>
          <template v-else-if="view.delivery === 'delivered'">{{
            t('settings.notifications.webhook.delivered', {
              time: format.dateTime(query.data.value?.last_delivery?.at ?? ''),
            })
          }}</template>
          <template v-else-if="view.delivery === 'waiting'">{{
            t('settings.notifications.webhook.waiting')
          }}</template>
          <template v-else>{{
            t(`settings.notifications.webhook.${view.delivery}`, {
              error:
                view.error === 'gone'
                  ? t('settings.notifications.webhook.gone')
                  : (view.error ?? t('settings.notifications.webhook.unknown')),
              time: format.dateTime(query.data.value?.last_delivery?.at ?? ''),
            })
          }}</template>
        </p>
        <div class="flex flex-wrap gap-2">
          <PendingButton
            v-if="!query.data.value || (dirty && !switching)"
            type="submit"
            :pending="busy"
            :disabled="!dirty"
            >{{
              view.state === 'saved'
                ? t('settings.notifications.webhook.save')
                : t('settings.notifications.webhook.create')
            }}</PendingButton
          >
          <template v-if="view.state === 'saved'">
            <PendingButton type="button" variant="outline" :pending="busy" @click="rotate">{{
              t('settings.notifications.webhook.rotate')
            }}</PendingButton>
            <PendingButton type="button" variant="outline" :pending="busy" @click="confirmingDelete = true">{{
              t('settings.notifications.webhook.delete')
            }}</PendingButton>
          </template>
        </div>
      </form>
    </ViewState>
    <ConfirmDialog
      v-model:open="confirmingDelete"
      :title="t('settings.notifications.webhook.deleteTitle')"
      :description="t('settings.notifications.webhook.deleteLost')"
      :confirm-label="t('settings.notifications.webhook.delete')"
      :cancel-label="t('dialog.cancel')"
      :busy="busy"
      @confirm="remove"
    />
  </div>
</template>
