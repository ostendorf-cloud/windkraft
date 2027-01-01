<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  cloudflarePlaceholder,
  hetznerHostingPlaceholder,
  operatorPlaceholders,
  selfHostingPlaceholder,
} from '#ui/operator'
import { browserStorage, privacySections } from '../legal/text'

// The blocks of the UI library with the sections of this site between them. The settings of the
// running image choose the blocks on hosting and on Cloudflare. No block names a hosting provider.
const { t, locale } = useI18n()
const switchLocalePath = useSwitchLocalePath()
const language = computed(() => (locale.value === 'de-DE' ? 'de-DE' : 'en-US'))

useLegalHead('/privacy', () => ({ title: t('privacy.title'), description: t('privacy.description') }))
</script>

<template>
  <CustomLegalPage
    :title="t('privacy.title')"
    :locale="locale"
    :operator="operatorPlaceholders"
    :missing-label="t('legal.missing')"
    :german-to="switchLocalePath('de-DE')"
  >
    <LegalHosting
      :locale="locale"
      :self-hosting="selfHostingPlaceholder"
      :hetzner-hosting="hetznerHostingPlaceholder"
    />
    <LegalCloudflare :locale="locale" :cloudflare="cloudflarePlaceholder" />
    <LegalController :locale="locale" :operator="operatorPlaceholders" />
    <LegalRights :locale="locale" />
    <LegalEncryption :locale="locale" :cloudflare="cloudflarePlaceholder" />
    <div :lang="language" class="flex flex-col gap-8">
      <section
        v-for="section in privacySections[language]"
        :id="section.id"
        :key="section.id"
        :aria-labelledby="section.id + '-title'"
        class="flex flex-col gap-3"
      >
        <h2 :id="section.id + '-title'" class="text-xl font-semibold">{{ section.title }}</h2>
        <p v-for="paragraph in section.paragraphs" :key="paragraph">{{ paragraph }}</p>
      </section>
    </div>
    <LegalLocalStorage :locale="locale">
      <p v-for="paragraph in browserStorage[language]" :key="paragraph">{{ paragraph }}</p>
    </LegalLocalStorage>
    <LegalServerLogs
      :locale="locale"
      :self-hosting="selfHostingPlaceholder"
      :hetzner-hosting="hetznerHostingPlaceholder"
    />
    <LegalContact :locale="locale" />
  </CustomLegalPage>
</template>
