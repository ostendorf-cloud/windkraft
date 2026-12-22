<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, LoaderCircle } from '@lucide/vue'

// What happened to the newest messages of the person. A `message` event reads them again.
const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const messages = useMessagesQuery(5)
const retry = useRetryMessage()

const items = computed(() => messages.data.value?.items ?? [])
const lines = computed(() => items.value.map((message) => ({ message, line: messageLine(message) })))

async function again(id: string) {
  try {
    await retry.mutateAsync(id)
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <ul v-if="lines.length > 0" class="flex flex-col gap-1.5 text-sm" :aria-label="t('messages.results')">
    <li
      v-for="{ message, line } in lines"
      :key="message.id"
      class="flex flex-wrap items-center gap-x-2 gap-y-1"
    >
      <LoaderCircle
        v-if="line.kind === 'sorting'"
        class="size-4 animate-spin text-muted-foreground"
        aria-hidden="true"
      />
      <CircleAlert v-else-if="line.kind === 'failed'" class="size-4 text-destructive" aria-hidden="true" />
      <span class="min-w-0 truncate">“{{ preview(message.body) }}”</span>
      <template v-if="line.kind === 'sorting'">
        <span class="text-muted-foreground" role="status">{{ t('messages.sorting') }}</span>
      </template>
      <template v-else-if="line.kind === 'failed'">
        <span class="text-destructive">{{ line.detail ?? t('messages.failed') }}</span>
        <UiButton
          variant="outline"
          size="sm"
          :disabled="retry.asyncStatus.value === 'loading'"
          @click="again(message.id)"
        >
          {{ t('messages.retry') }}
        </UiButton>
      </template>
      <template v-else>
        <span class="text-muted-foreground">{{ t(`messages.result.${line.kind}`) }}</span>
        <NuxtLink
          v-if="linkOf(line)"
          :to="localePath(linkOf(line) as string)"
          class="underline underline-offset-4"
        >
          <template v-if="line.kind === 'task'">{{
            t('messages.task', { number: line.number ?? 0 })
          }}</template>
          <template v-else>{{ t('messages.chat', { number: line.number ?? 0 }) }}</template>
        </NuxtLink>
      </template>
    </li>
  </ul>
</template>
