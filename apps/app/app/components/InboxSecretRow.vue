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

async function close(resolution: Schemas['CaughtSecretResolution']) {
  try {
    await mutations.closeSecret.mutateAsync({ id: props.item.id, resolution })
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <UiItem variant="outline" size="sm" class="data-[selected=true]:bg-accent" :data-selected="selected">
    <!-- The place of the running mark of a task row, so the texts line up. -->
    <UiItemMedia class="w-5" />
    <UiItemContent class="min-w-0 basis-48">
      <UiItemTitle class="w-full min-w-0">
        <span class="min-w-0 wrap-anywhere">
          {{ t(`inbox.secret.title.${secret.source}`, { name: secret.name, runner: secret.runner }) }}
        </span>
        <ItemLevelBadge :level="item.level" />
      </UiItemTitle>
      <p class="text-sm text-muted-foreground">{{ t(`inbox.secret.text.${secret.source}`) }}</p>
      <p v-if="item.task" class="text-sm wrap-anywhere">
        <span class="text-muted-foreground">{{ item.project_name }} · </span>
        <NuxtLink
          :to="to"
          class="underline underline-offset-4 max-sm:inline-block max-sm:py-3"
          :aria-current="selected ? 'true' : undefined"
        >
          #{{ item.task.number }} {{ item.task.title }}
        </NuxtLink>
      </p>
    </UiItemContent>
    <UiItemActions class="max-w-full flex-wrap justify-end max-sm:w-full max-sm:justify-start">
      <UiButton variant="outline" size="sm" class="max-sm:h-11" :disabled="busy" @click="close('replaced')">
        {{ t('inbox.secret.replaced') }}
      </UiButton>
      <UiButton
        v-if="secret.source === 'pattern'"
        variant="ghost"
        size="sm"
        class="max-sm:h-11"
        :disabled="busy"
        @click="close('not_a_login')"
      >
        {{ t('inbox.secret.notALogin') }}
      </UiButton>
    </UiItemActions>
  </UiItem>
</template>
