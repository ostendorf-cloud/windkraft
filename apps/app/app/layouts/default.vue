<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const createTask = useCreateTask()
const route = useRoute()

useLiveUpdates()
useFocusMainHeading()

// The key `c` opens "New task", except while a person types or a dialog is open.
function onKeydown(event: KeyboardEvent) {
  if (event.key !== createTaskKey || event.metaKey || event.ctrlKey || event.altKey) return
  if (isTyping(event.target) || isOverlayOpen()) return
  event.preventDefault()
  createTask.show()
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <UiSidebarProvider>
    <SkipLink />
    <AppSidebar />
    <UiSidebarInset id="main" tabindex="-1" class="min-w-0 outline-none">
      <header class="sticky top-0 z-10 flex h-14 items-center gap-2 border-b bg-background px-4 md:hidden">
        <CustomSidebarTrigger :label="t('nav.toggle')" />
        <span class="shrink-0 font-semibold">{{ t('app.name') }}</span>
        <InstanceBadge />
        <PhoneStatus class="ml-auto shrink-0" />
      </header>
      <StatusLine
        class="mx-auto w-full"
        :class="route.meta.settingsFrame ? 'max-w-[880px]' : 'max-w-[1280px]'"
      />
      <div class="flex-1 p-4 md:p-8">
        <!-- On a computer the status line says it. Some pages have a notice of their own. -->
        <OrchestratorNotice v-if="!route.meta.ownOrchestratorNotice" link class="mb-4 md:hidden" />
        <slot v-if="route.meta.settingsFrame" />
        <CustomPageFrame v-else kind="full"><slot /></CustomPageFrame>
      </div>
    </UiSidebarInset>
    <CreateTaskDialog />
    <UiToaster />
  </UiSidebarProvider>
</template>
