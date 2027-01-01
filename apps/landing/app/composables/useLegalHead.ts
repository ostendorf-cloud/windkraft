// SPDX-License-Identifier: Elastic-2.0

import { productName } from '../../shared/product'
import { ogHeight, ogPath, ogWidth } from '../../shared/og'
import { buildHead } from '../../shared/seo'

// The head of the imprint and the privacy page. Both are indexed and in the sitemap.
export function useLegalHead(
  path: '/imprint' | '/privacy',
  text: () => { title: string; description: string },
) {
  const { t, locale } = useI18n()
  const settings = useSiteSettings()

  useHead(() =>
    buildHead({
      settings,
      locale: locale.value,
      path,
      title: `${productName}: ${text().title}`,
      description: text().description,
      image: {
        url: `${settings.siteUrl}${ogPath(locale.value)}`,
        width: ogWidth,
        height: ogHeight,
        alt: t('hero.pictureAlt'),
      },
    }),
  )
}
