<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { incomingStates, type Schemas } from '@windkraft/api-client'
import { ExternalLink } from '@lucide/vue'

// The issues of the sources. A waiting item needs a decision. The text of an issue comes from outside: it is
// shown as plain text, never as HTML or Markdown.
const { t } = useI18n()
const localePath = useLocalePath()
const settingsLink = useSettingsLink()
const notify = useNotify()
const mutations = useAdminMutations()
useHead({ title: () => t('nav.incoming') })

const stateParam = useQueryParam('state')
const state = computed<Schemas['IncomingState'] | undefined>(
  () => incomingStates.find((s) => s === stateParam.value) ?? 'waiting',
)
const stateModel = computed({
  get: () => state.value ?? 'waiting',
  set: (value: string) => {
    stateParam.value = value === 'waiting' ? null : value
  },
})
const stateOptions = computed(() =>
  incomingStates.map((s) => ({ value: s, label: t(`incoming.state.${s}`) })),
)

const { query, items, waiting } = useIncomingListQuery(state)
const status = useViewState(query, () => items.value.length)
const busy = ref(new Set<string>())

const menuId = (id: string) => `incoming-${id}-menu`
const leaveRow = useRowFocus(
  () => items.value.map((item) => item.id),
  (id) => document.getElementById(menuId(id)),
)

async function ignore(item: Schemas['IncomingItem'], button: HTMLElement) {
  if (busy.value.has(item.id)) return
  const stay = leaveRow(item.id, button)
  if (!(await decide(item, 'ignore'))) stay()
}

/** Whether the server took the decision. */
async function decide(item: Schemas['IncomingItem'], action: 'accept' | 'ignore'): Promise<boolean> {
  if (busy.value.has(item.id)) return false
  busy.value.add(item.id)
  try {
    if (action === 'accept') {
      await mutations.acceptIncoming.mutateAsync(item.id)
      notify.success(t('incoming.accepted'))
    } else {
      await mutations.ignoreIncoming.mutateAsync(item.id)
      notify.success(t('incoming.ignored'))
    }
    return true
  } catch (error) {
    notify.failure(error)
    return false
  } finally {
    busy.value.delete(item.id)
  }
}
</script>

<template>
  <ViewFrame
    :title="waiting > 0 ? t('incoming.titleWithCount', { count: waiting }) : t('nav.incoming')"
    :status="status"
    :error="query.error.value"
    :empty-title="t(`incoming.empty.${state}.title`)"
    :empty-text="t(`incoming.empty.${state}.text`)"
    @retry="query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="stateModel" :label="t('filters.state')" :options="stateOptions" />
    </template>
    <template #empty-action>
      <UiButton as-child variant="outline">
        <NuxtLink :to="settingsLink('sources')">{{ t('incoming.empty.action') }}</NuxtLink>
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="item in items" :key="item.id">
        <ListRow
          :title="item.title"
          :line="[
            item.source_name,
            item.number_label,
            item.author && t('incoming.by', { author: item.author }),
          ]"
        >
          <!-- What a person decides from, so only while the item waits. -->
          <template v-if="item.state === 'waiting' && item.body" #details>
            <p class="line-clamp-3 text-sm whitespace-pre-wrap wrap-anywhere">{{ item.body }}</p>
          </template>
          <template #badges>
            <ul
              v-if="item.labels.length > 0"
              :aria-label="t('incoming.labels')"
              class="flex max-w-full flex-wrap justify-end gap-1 max-sm:justify-start"
            >
              <li v-for="l in item.labels" :key="l" class="max-w-full">
                <UiBadge variant="secondary" class="max-w-full shrink whitespace-normal wrap-anywhere">{{
                  l
                }}</UiBadge>
              </li>
            </ul>
            <UiBadge variant="outline">{{ t(`incoming.state.${item.state}`) }}</UiBadge>
          </template>
          <template v-if="item.state === 'waiting' || item.task_id" #action>
            <PendingButton
              v-if="item.state === 'waiting'"
              size="sm"
              :pending="busy.has(item.id)"
              :aria-label="t('incoming.startLabel', { title: item.title })"
              @click="decide(item, 'accept')"
            >
              {{ t('incoming.start') }}
            </PendingButton>
            <UiButton v-else as-child size="sm" variant="outline">
              <NuxtLink :to="localePath(`/tasks/${item.task_id}`)">{{ t('incoming.openTask') }}</NuxtLink>
            </UiButton>
          </template>
          <template v-if="item.state === 'waiting' || safeIssueUrl(item.url)" #menu>
            <RowMenu :id="menuId(item.id)" v-slot="{ choose }" :name="item.title">
              <UiDropdownMenuItem
                v-if="item.state === 'waiting'"
                :disabled="busy.has(item.id)"
                @select="choose((button) => ignore(item, button))"
              >
                {{ t('incoming.ignore') }}
              </UiDropdownMenuItem>
              <UiDropdownMenuItem v-if="safeIssueUrl(item.url)" as-child>
                <a :href="safeIssueUrl(item.url) ?? undefined" target="_blank" rel="noopener noreferrer">
                  {{ t('incoming.openIssue') }}
                  <ExternalLink />
                  <span class="sr-only">{{ t('incoming.newTab') }}</span>
                </a>
              </UiDropdownMenuItem>
            </RowMenu>
          </template>
        </ListRow>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
