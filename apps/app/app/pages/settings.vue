<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.settings') })

const session = useSessionStore()
const scheduler = useSchedulerQuery()
const status = useViewState(scheduler, () => (scheduler.data.value ? 1 : 0))
</script>

<template>
  <ViewFrame
    :title="t('nav.settings')"
    :status="status"
    :error="scheduler.error.value"
    :empty-title="t('settings.empty.title')"
    :empty-text="t('settings.empty.text')"
    @retry="scheduler.refetch()"
  >
    <div v-if="scheduler.data.value" class="flex flex-col gap-6">
      <div class="flex flex-col gap-1">
        <h2 class="text-sm font-semibold">{{ t('settings.account') }}</h2>
        <p class="text-sm text-muted-foreground">{{ session.user?.github_login }}</p>
      </div>
      <div class="flex flex-col gap-2">
        <h2 class="text-sm font-semibold">{{ t('settings.scheduler.title') }}</h2>
        <p class="text-sm">
          {{ scheduler.data.value.paused ? t('settings.scheduler.paused') : t('settings.scheduler.running') }}
        </p>
        <p class="text-sm text-muted-foreground">
          {{
            t(
              'settings.scheduler.waiting',
              { count: scheduler.data.value.waiting },
              scheduler.data.value.waiting,
            )
          }}
        </p>
      </div>
    </div>
  </ViewFrame>
</template>
