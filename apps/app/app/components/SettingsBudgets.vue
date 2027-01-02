<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'

// The daily and the monthly budget of each account that pays per token. The scheduler starts no new run on an
// account that spent its daily budget in the current UTC day or its monthly budget in the current UTC month.
// The cost is an estimate, and a running run is never stopped.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const budgets = useBudgetsQuery()
const status = useViewState(budgets, () => (budgets.data.value ? 1 : 0))

const drafts = ref<BudgetDraft[]>([])
const problems = ref<Record<number, BudgetProblem>>({})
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

/** The lines under a row: what the account spent against each budget it has. */
function spentLines(account: string): { key: string; text: string; over: boolean }[] {
  const row = spent.value.get(account)
  if (!row) return []
  const lines: { key: string; text: string; over: boolean }[] = []
  if (row.daily_usd !== null)
    lines.push({
      key: 'day',
      text: t('settings.budgets.spentToday', {
        spent: format.cost(row.spent_today_usd),
        budget: format.cost(row.daily_usd),
      }),
      over: row.spent_today_usd >= row.daily_usd,
    })
  if (row.monthly_usd !== null)
    lines.push({
      key: 'month',
      text: t('settings.budgets.spent', {
        spent: format.cost(row.spent_usd),
        budget: format.cost(row.monthly_usd),
      }),
      over: row.spent_usd >= row.monthly_usd,
    })
  return lines
}

function add() {
  drafts.value.push({ account: '', monthly: '', daily: '' })
  edit()
}

function remove(index: number) {
  drafts.value.splice(index, 1)
  problems.value = {}
  edit(true)
}

const { edit, commitField, commit, retry, retryable } = useSettingWrite(touched, failure, () => {
  if (!touched.value) return
  const result = budgetBody(drafts.value)
  problems.value = result.errors
  if (Object.keys(result.errors).length > 0) return
  return async (current, latest) => {
    failure.value = null
    busy.value = true
    try {
      const saved = await mutations.replaceBudgets.mutateAsync(result.body)
      if (!current()) return
      drafts.value = budgetDrafts(saved)
      touched.value = false
      notify.success(t('settings.budgets.done'))
    } catch (error) {
      if (!latest()) return
      failure.value = failureText(error, t)
    } finally {
      busy.value = false
    }
  }
})
</script>

<template>
  <CustomSettingsCard :title="t('settings.budgets.title')" :description="t('settings.budgets.text')">
    <ViewState :status="status" :error="budgets.error.value" shape="form" @retry="budgets.refetch()">
      <form
        novalidate
        class="flex flex-col gap-4"
        @submit.prevent="commit"
        @change="commitField"
        @keydown.enter="commitField"
      >
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <ViewState
          :status="drafts.length === 0 ? 'empty' : 'content'"
          :empty-text="t('settings.budgets.none')"
        >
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
                  @update:model-value="edit()"
                />
              </div>
              <div class="w-40">
                <TextField
                  v-model="draft.daily"
                  :label="t('settings.budgets.daily')"
                  type="text"
                  :error="
                    problems[index] === 'daily' || problems[index] === 'none'
                      ? `settings.budgets.problem.${problems[index]}`
                      : undefined
                  "
                  @update:model-value="edit()"
                />
              </div>
              <div class="w-40">
                <TextField
                  v-model="draft.monthly"
                  :label="t('settings.budgets.monthly')"
                  type="text"
                  :error="problems[index] === 'monthly' ? 'settings.budgets.problem.monthly' : undefined"
                  @update:model-value="edit()"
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
                v-for="line in spentLines(draft.account)"
                :key="line.key"
                class="basis-full text-sm"
                :class="line.over ? 'text-destructive' : 'text-muted-foreground'"
              >
                {{ line.text }}
              </p>
            </li>
          </ul>
        </ViewState>
        <div class="flex flex-wrap gap-3">
          <UiButton type="button" variant="outline" @click="add">
            <Plus />
            {{ t('settings.budgets.add') }}
          </UiButton>
          <PendingButton v-if="retryable" type="button" :pending="busy" @mousedown.prevent @click="retry">{{
            t('states.error.retry')
          }}</PendingButton>
        </div>
      </form>
    </ViewState>
  </CustomSettingsCard>
</template>
