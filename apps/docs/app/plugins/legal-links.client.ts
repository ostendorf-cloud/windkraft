import { loadLegalLinks } from '../utils/legal-settings'

// Sets the links of the footer from the settings of the running image.
//
// The layer reads `duxt.legal` from the app config. In a production build it takes one snapshot of
// that config at the first read and never looks again, so a change after the page rendered does not
// reach the footer. The plugin therefore runs before the first render: Nuxt waits for it, it fetches
// the small settings file from its own origin, and updateAppConfig changes the config before the
// layer reads it. The prerendered HTML has no legal row, so the hydration adds it and Vue patches
// the footer. No value means no change, and the footer shows no link.
export default defineNuxtPlugin({
  name: 'legal-links',
  async setup() {
    const links = await loadLegalLinks()
    if (links.imprint !== undefined || links.privacyPolicy !== undefined) {
      updateAppConfig({ duxt: { legal: links } })
    }
  },
})
