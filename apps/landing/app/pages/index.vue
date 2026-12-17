<script setup lang="ts">
import { buildHead } from '../../shared/seo'
import { shotHeight, shotWidth } from '../../shared/shots'

// The page is thin: it sets the head and lists the sections.
const { t, locale } = useI18n()
const settings = useSiteSettings()
const shots = useShots()

useHead(() =>
  buildHead({
    settings,
    locale: locale.value,
    title: t('meta.title'),
    description: t('meta.description'),
    image: {
      url: `${settings.siteUrl}${shots.value.light.src}`,
      width: shotWidth,
      height: shotHeight,
      alt: t('hero.pictureAlt'),
    },
  }),
)
</script>

<template>
  <div>
    <HeroSection />
    <FeaturesSection />
    <HowSection />
    <SelfHostSection />
    <ClosingCta />
  </div>
</template>
