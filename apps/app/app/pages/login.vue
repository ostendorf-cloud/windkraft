<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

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
  const url = new URL(`${$settings.api_url}/v1/auth/github/login`)
  url.searchParams.set('return_to', returnTo.value)
  window.location.assign(url.toString())
}
</script>

<template>
  <ViewFrame :title="t('login.title')">
    <template #intro>
      <p>{{ t('login.text') }}</p>
    </template>
    <UiAlert v-if="errorCode" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t(errorMessageKey(errorCode)) }}</UiAlertDescription>
    </UiAlert>
    <div>
      <UiButton @click="signIn">{{ t('login.button') }}</UiButton>
    </div>
    <LegalLinks />
  </ViewFrame>
</template>
