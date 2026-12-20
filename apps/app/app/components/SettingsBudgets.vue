<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'

// The monthly budget of each account that pays per token. The scheduler starts no new run on an account that
// spent its budget in the current UTC month. The cost is an estimate, and a running run is never stopped.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const budgets = useBudgetsQuery()

const drafts = ref<BudgetDraft[]>([])
const problems = ref<Record<number, 'account' | 'monthly' | 'duplicate'>>({})
const failure = ref<string | null>(null)
const busy = ref(false)

// The form follows the server until the person changes something.
const touched = ref(false)
watch(
  () => budgets.data.value,
  (value) => {
    if (!value || touched.value) return
    drafts.value = budgetDrafts(value)
  },
  { immediate: true },
)

const spent = computed(() => new Map((budgets.data.value ?? []).map((b) => [b.account, b])))

function edit() {
  touched.value = true
}

function add() {
  drafts.value.push({ account: '', monthly: '' })
  edit()
}

function remove(index: number) {
  drafts.value.splice(index, 1)
  problems.value = {}
  edit()
}

async function save() {
  failure.value = null
  const result = budgetBody(drafts.value)
  problems.value = result.errors
  if (Object.keys(result.errors).length > 0) return
  busy.value = true
  try {
    const saved = await mutations.replaceBudgets.mutateAsync(result.body)
    drafts.value = budgetDrafts(saved)
    touched.value = false
    notify.success(t('settings.budgets.done'))
  } catch (error) {
    failure.value = t(describeFailure(error).messageKey)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.budgets.title') }}</h2>
      <UiCardDescription>{{ t('settings.budgets.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <div v-if="budgets.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-10" />
      </div>
      <UiAlert
        v-else-if="budgets.status.value === 'error' && !budgets.data.value"
        variant="destructive"
        role="alert"
      >
        <UiAlertDescription>
          <p>{{ t(describeFailure(budgets.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="budgets.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <form v-else novalidate class="flex flex-col gap-4" @submit.prevent="save">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <p v-if="drafts.length === 0" class="text-sm text-muted-foreground">
          {{ t('settings.budgets.none') }}
        </p>
        <ul class="flex flex-col gap-4">
          <li v-for="(draft, index) in drafts" :key="index" class="flex flex-wrap items-start gap-3">
            <div class="min-w-48 flex-1">
              <TextField
                v-model="draft.account"
                :label="t('settings.budgets.account')"
                mono
                :maxlength="60"
                :error="
                  problems[index] === 'account' || problems[index] === 'duplicate'
                    ? `settings.budgets.problem.${problems[index]}`
                    : undefined
                "
                @update:model-value="edit"
              />
            </div>
            <div class="w-40">
              <TextField
                v-model="draft.monthly"
                :label="t('settings.budgets.monthly')"
                type="text"
                :error="problems[index] === 'monthly' ? 'settings.budgets.problem.monthly' : undefined"
                @update:model-value="edit"
              />
            </div>
            <div class="flex flex-col gap-2 pt-7">
              <UiButton
                type="button"
                variant="outline"
                size="icon"
                :aria-label="t('settings.budgets.remove', { account: draft.account || String(index + 1) })"
                @click="remove(index)"
              >
                <Trash2 />
              </UiButton>
            </div>
            <p
              v-if="spent.get(draft.account)"
              class="basis-full text-sm text-muted-foreground"
              :class="{ 'text-destructive': spent.get(draft.account)?.exceeded }"
            >
              {{
                t('settings.budgets.spent', {
                  spent: format.cost(spent.get(draft.account)?.spent_usd ?? 0),
                  budget: format.cost(spent.get(draft.account)?.monthly_usd ?? 0),
                })
              }}
            </p>
          </li>
        </ul>
        <div class="flex flex-wrap gap-3">
          <UiButton type="button" variant="outline" @click="add">
            <Plus />
            {{ t('settings.budgets.add') }}
          </UiButton>
          <UiButton type="submit" :disabled="busy">{{ t('settings.budgets.save') }}</UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
