<template>
  <div class="min-h-dvh">
    <SkipLink />
    <SiteHeader />
    <main id="main" tabindex="-1" class="outline-none">
      <slot />
    </main>
    <SiteFooter />
  </div>
</template>
