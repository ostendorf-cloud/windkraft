<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'
import { providerBillings, providerFamilies } from '@windkraft/api-client'

// The provider accounts: one login of an agent program each, with its model family, billing and reserve, and
// the setting that keeps a review away from the family that wrote the change.
const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useAdminMutations()
const accounts = useProviderAccountsQuery()
const settings = useSettingsQuery()

const drafts = ref<ProviderDraft[]>([])
const problems = ref<Record<number, ProviderProblem>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => accounts.data.value,
  (value) => {
    if (!value || touched.value) return
    drafts.value = providerDrafts(value)
  },
  { immediate: true },
)

const live = computed(() => new Map((accounts.data.value ?? []).map((account) => [account.name, account])))
const familyOptions = computed(() =>
  providerFamilies.map((family) => ({ value: family, label: label('provider.family', family) })),
)
const billingOptions = computed(() =>
  providerBillings.map((billing) => ({ value: billing, label: label('provider.billing', billing) })),
)

function edit() {
  touched.value = true
}

function add() {
  drafts.value.push({
    name: '',
    family: 'anthropic',
    billing: 'unknown',
    extra_usage: false,
    reserve: '20',
    public_projects: true,
  })
  edit()
}

function remove(index: number) {
  drafts.value.splice(index, 1)
  problems.value = {}
  edit()
}

async function save() {
  failure.value = null
  const result = providerBody(drafts.value)
  problems.value = result.errors
  if (Object.keys(result.errors).length > 0) return
  busy.value = true
  try {
    const saved = await mutations.replaceProviderAccounts.mutateAsync(result.body)
    drafts.value = providerDrafts(saved)
    touched.value = false
    notify.success(t('settings.providers.done'))
  } catch (error) {
    failure.value = t(describeFailure(error).messageKey)
  } finally {
    busy.value = false
  }
}

const independentBusy = ref(false)

async function setIndependent(value: boolean) {
  const current = settings.data.value
  if (!current) return
  independentBusy.value = true
  try {
    await mutations.replaceSettings.mutateAsync({ ...current, independent_family: value })
    notify.success(t('settings.providers.independent.done'))
  } catch (error) {
    notify.failure(error)
  } finally {
    independentBusy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.providers.title') }}</h2>
      <UiCardDescription>{{ t('settings.providers.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <div v-if="accounts.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-10" />
        <UiSkeleton class="h-24" />
      </div>
      <UiAlert
        v-else-if="accounts.status.value === 'error' && !accounts.data.value"
        variant="destructive"
        role="alert"
      >
        <UiAlertDescription>
          <p>{{ t(describeFailure(accounts.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="accounts.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <div v-else class="flex flex-col gap-6">
        <UiField orientation="horizontal">
          <UiSwitch
            id="provider-independent-family"
            :model-value="settings.data.value?.independent_family ?? false"
            :disabled="!settings.data.value || independentBusy"
            @update:model-value="setIndependent($event === true)"
          />
          <UiFieldContent>
            <UiFieldLabel for="provider-independent-family">{{
              t('settings.providers.independent.label')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('settings.providers.independent.hint') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>

        <form novalidate class="flex flex-col gap-4" @submit.prevent="save">
          <UiAlert v-if="failure" variant="destructive" role="alert">
            <UiAlertDescription>{{ failure }}</UiAlertDescription>
          </UiAlert>
          <p v-if="drafts.length === 0" class="text-sm text-muted-foreground">
            {{ t('settings.providers.none') }}
          </p>
          <ul class="flex flex-col gap-6">
            <li
              v-for="(draft, index) in drafts"
              :key="index"
              class="flex flex-col gap-3 rounded-md border p-4"
              :data-testid="`provider-${draft.name}`"
            >
              <div class="flex flex-wrap items-start gap-3">
                <div class="min-w-48 flex-1">
                  <TextField
                    v-model="draft.name"
                    :label="t('settings.providers.field.name')"
                    :hint="t('settings.providers.field.nameHint')"
                    mono
                    :maxlength="60"
                    :error="
                      problems[index] === 'name' || problems[index] === 'duplicate'
                        ? `settings.providers.problem.${problems[index]}`
                        : undefined
                    "
                    @update:model-value="edit"
                  />
                </div>
                <div class="pt-7">
                  <UiButton
                    type="button"
                    variant="outline"
                    size="icon"
                    :aria-label="t('settings.providers.remove', { account: draft.name || String(index + 1) })"
                    @click="remove(index)"
                  >
                    <Trash2 />
                  </UiButton>
                </div>
              </div>
              <div class="grid gap-3 sm:grid-cols-3">
                <SelectField
                  v-model="draft.family"
                  :label="t('settings.providers.field.family')"
                  :hint="t('settings.providers.field.familyHint')"
                  :options="familyOptions"
                  @update:model-value="edit"
                />
                <SelectField
                  v-model="draft.billing"
                  :label="t('settings.providers.field.billing')"
                  :hint="t('settings.providers.field.billingHint')"
                  :options="billingOptions"
                  @update:model-value="edit"
                />
                <TextField
                  v-model="draft.reserve"
                  :label="t('settings.providers.field.reserve')"
                  :hint="t('settings.providers.field.reserveHint')"
                  type="number"
                  :min="0"
                  :max="90"
                  :error="problems[index] === 'reserve' ? 'settings.providers.problem.reserve' : undefined"
                  @update:model-value="edit"
                />
              </div>
              <UiField orientation="horizontal">
                <UiCheckbox
                  :id="`provider-public-${index}`"
                  v-model="draft.public_projects"
                  @update:model-value="edit"
                />
                <UiFieldContent>
                  <UiFieldLabel :for="`provider-public-${index}`">{{
                    t('settings.providers.field.publicProjects')
                  }}</UiFieldLabel>
                  <UiFieldDescription>{{
                    t('settings.providers.field.publicProjectsHint')
                  }}</UiFieldDescription>
                  <p
                    v-if="storedSignInWarning(draft)"
                    class="text-sm text-muted-foreground"
                    data-testid="provider-public-warning"
                  >
                    {{ t('settings.providers.field.publicProjectsWarning') }}
                    <a
                      :href="codexPublicRepoWarningUrl"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="text-primary underline underline-offset-4"
                    >
                      {{ t('settings.providers.field.publicProjectsWarningSource') }}
                    </a>
                  </p>
                </UiFieldContent>
              </UiField>
              <UiField orientation="horizontal">
                <UiCheckbox
                  :id="`provider-extra-${index}`"
                  v-model="draft.extra_usage"
                  @update:model-value="edit"
                />
                <UiFieldContent>
                  <UiFieldLabel :for="`provider-extra-${index}`">{{
                    t('settings.providers.field.extraUsage')
                  }}</UiFieldLabel>
                  <UiFieldDescription>{{ t('settings.providers.field.extraUsageHint') }}</UiFieldDescription>
                </UiFieldContent>
              </UiField>
              <template v-if="live.get(draft.name)">
                <p class="text-sm text-muted-foreground">
                  {{
                    live.get(draft.name)?.quota_left_percent == null
                      ? t('settings.providers.quotaUnknown')
                      : t('settings.providers.quota', {
                          percent: live.get(draft.name)?.quota_left_percent,
                          time: format.dateTime(live.get(draft.name)?.quota_observed_at ?? ''),
                        })
                  }}
                </p>
                <p v-if="live.get(draft.name)?.blocked_by" class="text-sm text-destructive" role="status">
                  {{
                    t('settings.providers.blocked', {
                      reason: label('provider.blocked', live.get(draft.name)?.blocked_by ?? ''),
                    })
                  }}
                </p>
              </template>
            </li>
          </ul>
          <div class="flex flex-wrap gap-3">
            <UiButton type="button" variant="outline" @click="add">
              <Plus />
              {{ t('settings.providers.add') }}
            </UiButton>
            <UiButton type="submit" :disabled="busy">{{ t('settings.providers.save') }}</UiButton>
          </div>
        </form>
      </div>
    </UiCardContent>
  </UiCard>
</template>
