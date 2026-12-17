<script setup lang="ts">
definePageMeta({ layout: 'blank' })

const { t, locale, locales } = useI18n()
const { $settings } = useNuxtApp()
const route = useRoute()

useHead({ title: () => t('login.title') })

const localeCodes = computed(() => locales.value.map((l) => l.code))
const returnTo = computed(
  () => safeReturnPath(route.query.return_to, localeCodes.value) ?? `/${locale.value}/inbox`,
)
const errorCode = computed(() => {
  const value = route.query.error
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' && first !== '' ? first : null
})

function signIn() {
  const url = new URL(`${$settings.api_url}/api/v1/auth/github/login`)
  url.searchParams.set('return_to', returnTo.value)
  window.location.assign(url.toString())
}
</script>

<template>
  <section class="flex flex-col gap-6">
    <h1 class="text-lg font-semibold">{{ t('login.title') }}</h1>
    <p class="text-muted-foreground">{{ t('login.text') }}</p>
    <p
      v-if="errorCode"
      role="alert"
      class="flex items-start gap-2 rounded-control border border-destructive p-3 text-sm text-destructive"
    >
      <Icon name="lucide:circle-alert" class="mt-0.5 shrink-0" aria-hidden="true" />
      {{ t(errorMessageKey(errorCode)) }}
    </p>
    <div>
      <BaseButton variant="primary" @click="signIn">{{ t('login.button') }}</BaseButton>
    </div>
  </section>
</template>
