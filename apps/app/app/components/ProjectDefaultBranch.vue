<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What the server last saw of the default branch of a project, and the hold of its merges.
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{
  checks: Schemas['DefaultBranchChecks']
  branch: string
  busy?: boolean
}>()
const emit = defineEmits<{ lift: [] }>()

const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const label = useEnumLabel()

const hold = computed(() => props.checks.merge_hold ?? null)
const held = computed(() => hold.value !== null && !hold.value.lifted_at)

/** The address of a check run, when it is one a person can safely open. */
function link(url: string): string | undefined {
  return url.startsWith('https://') ? url : undefined
}
</script>

<template>
  <div class="flex min-w-0 flex-col items-start gap-1 text-sm">
    <p class="flex max-w-full flex-wrap items-center gap-2">
      <span class="min-w-0 wrap-anywhere text-muted-foreground">{{ branch }}</span>
      <UiBadge :variant="checks.state === 'red' ? 'destructive' : 'secondary'">
        {{ label('project.branch.state', checks.state) }}
      </UiBadge>
    </p>
    <p v-if="checks.state === 'no_access'" class="text-muted-foreground">
      {{ t('project.branch.noAccess') }}
    </p>
    <p v-if="checks.error" class="max-w-full wrap-anywhere text-muted-foreground">
      {{ t('project.branch.error', { error: checks.error }) }}
    </p>
    <template v-if="hold">
      <p role="status">
        {{
          held
            ? t('project.branch.held', { time: format.dateTime(hold.since) })
            : t('project.branch.lifted', { time: format.dateTime(hold.lifted_at) })
        }}
      </p>
      <ul
        v-if="checks.red_checks.length > 0"
        class="flex max-w-full flex-col gap-0.5"
        :aria-label="t('project.branch.redChecks')"
      >
        <li v-for="check in checks.red_checks" :key="check.name + check.url" class="min-w-0 wrap-anywhere">
          <a
            v-if="link(check.url)"
            :href="link(check.url)"
            target="_blank"
            rel="noopener noreferrer"
            class="text-primary underline underline-offset-4"
            >{{ check.name }}</a
          >
          <span v-else>{{ check.name }}</span>
        </li>
      </ul>
      <p v-if="hold.repair_task_id">
        <NuxtLink
          :to="localePath(`/tasks/${hold.repair_task_id}`)"
          class="text-primary underline underline-offset-4"
        >
          {{ t('project.branch.repair', { number: hold.repair_task_number ?? '' }) }}
        </NuxtLink>
      </p>
      <PendingButton v-if="held" variant="outline" size="sm" :pending="busy" @click="emit('lift')">
        {{ t('project.branch.lift') }}
      </PendingButton>
    </template>
  </div>
</template>
