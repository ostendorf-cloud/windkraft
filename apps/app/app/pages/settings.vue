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
    <div v-if="scheduler.data.value" class="flex max-w-xl flex-col gap-6">
      <UiCard>
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('settings.account') }}</h2>
          <UiCardDescription>{{ session.user?.github_login }}</UiCardDescription>
        </UiCardHeader>
      </UiCard>
      <UiCard>
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('settings.scheduler.title') }}</h2>
          <UiCardDescription>
            {{
              scheduler.data.value.paused ? t('settings.scheduler.paused') : t('settings.scheduler.running')
            }}
          </UiCardDescription>
        </UiCardHeader>
        <UiCardContent class="text-sm text-muted-foreground">
          {{
            t(
              'settings.scheduler.waiting',
              { count: scheduler.data.value.waiting },
              scheduler.data.value.waiting,
            )
          }}
        </UiCardContent>
      </UiCard>
    </div>
  </ViewFrame>
</template>
