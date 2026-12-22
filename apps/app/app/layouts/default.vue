<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const createTask = useCreateTask()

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
      <header class="flex h-14 items-center gap-2 border-b px-4 md:hidden">
        <CustomSidebarTrigger :label="t('nav.toggle')" />
        <span class="font-semibold">{{ t('app.name') }}</span>
        <InstanceBadge />
      </header>
      <StatusLine />
      <div class="flex-1 p-4 md:p-8">
        <slot />
      </div>
    </UiSidebarInset>
    <CreateTaskDialog />
    <UiToaster />
  </UiSidebarProvider>
</template>
