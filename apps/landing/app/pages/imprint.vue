<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { operatorPlaceholders } from '#ui/operator'

// The frame and the text come from the UI library. The operator comes from the settings of the
// running image.
const { t, locale } = useI18n()
const switchLocalePath = useSwitchLocalePath()

useLegalHead('/imprint', () => ({ title: t('imprint.title'), description: t('imprint.description') }))
</script>

<template>
  <CustomLegalPage
    :title="t('imprint.title')"
    :locale="locale"
    :operator="operatorPlaceholders"
    :missing-label="t('legal.missing')"
    :german-to="switchLocalePath('de-DE')"
  >
    <CustomLegalOperator kind="imprint" :locale="locale" :operator="operatorPlaceholders" />
  </CustomLegalPage>
</template>
