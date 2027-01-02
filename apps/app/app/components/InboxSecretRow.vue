<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// A caught secret that waits until a person closes it. The row holds buttons, so only the
// task inside it is a link.
const props = defineProps<{
  item: Schemas['InboxItem']
  secret: Schemas['CaughtSecret']
  selected: boolean
}>()

const { t } = useI18n()
const route = useRoute()
const notify = useNotify()
const mutations = useTaskMutations()

const to = computed(() => ({
  query: { ...route.query, task: props.item.task?.id, proposal: undefined },
}))
const busy = computed(() => mutations.closeSecret.isLoading.value)
const title = computed(() =>
  t(`inbox.secret.title.${props.secret.source}`, {
    name: props.secret.name,
    runner: props.secret.runner,
  }),
)

async function close(resolution: Schemas['CaughtSecretResolution']) {
  if (busy.value) return
  try {
    await mutations.closeSecret.mutateAsync({ id: props.item.id, resolution })
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <ListRow :title="title" :selected="selected">
    <!-- The place of the running mark of a task row, so the texts line up. -->
    <template #media />
    <template v-if="item.task" #line>
      <span>{{ item.project_name }}</span>{{ ' · ' }}
      <NuxtLink
        :to="to"
        class="underline underline-offset-4 max-sm:inline-block max-sm:py-3"
        :aria-current="selected ? 'true' : undefined"
      >
        #{{ item.task.number }} {{ item.task.title }}
      </NuxtLink>
    </template>
    <template #details>
      <p class="text-sm text-muted-foreground">{{ t(`inbox.secret.text.${secret.source}`) }}</p>
    </template>
    <template #badges>
      <ItemLevelBadge :level="item.level" />
    </template>
    <template #action>
      <PendingButton
        variant="outline"
        size="sm"
        class="max-sm:h-11"
        :pending="busy"
        @click="close('replaced')"
      >
        {{ t('inbox.secret.replaced') }}
      </PendingButton>
    </template>
    <template v-if="secret.source === 'pattern'" #menu>
      <RowMenu :name="title" class="max-sm:size-11">
        <UiDropdownMenuItem :disabled="busy" @select="close('not_a_login')">
          {{ t('inbox.secret.notALogin') }}
        </UiDropdownMenuItem>
      </RowMenu>
    </template>
  </ListRow>
</template>
