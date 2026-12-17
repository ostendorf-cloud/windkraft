<script setup lang="ts">
const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <footer class="border-t px-4 py-10 sm:px-6">
    <div class="mx-auto flex max-w-6xl flex-col gap-6 sm:flex-row sm:items-center sm:justify-between">
      <div class="flex flex-col gap-2">
        <span class="flex items-center gap-2 font-semibold">
          <RotorMark />
          {{ t('app.name') }}
        </span>
        <p class="text-sm text-muted-foreground">{{ t('footer.licence') }}</p>
      </div>
      <nav :aria-label="t('footer.label')">
        <ul class="flex flex-wrap gap-x-6 gap-y-2 text-sm">
          <li>
            <a
              class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :href="links.docs"
              >{{ t('footer.docs') }}</a
            >
          </li>
          <li>
            <a
              class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :href="links.security"
              >{{ t('footer.security') }}</a
            >
          </li>
          <li>
            <a
              class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :href="links.repository"
              >{{ t('footer.github') }}</a
            >
          </li>
          <li>
            <a
              class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :href="links.licence"
              >{{ t('footer.licenceLink') }}</a
            >
          </li>
          <li>
            <a
              class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :href="links.app"
              >{{ t('footer.app') }}</a
            >
          </li>
        </ul>
      </nav>
    </div>
  </footer>
</template>
