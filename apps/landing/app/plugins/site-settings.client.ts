import { loadSiteConfig } from '../../shared/runtime'

// Reads the settings that the operator set when the image runs. It starts after the page is
// hydrated, so the first paint is the prerendered page, and it never blocks the page. The links
// change their address in place, and the legal links appear in the footer.
export default defineNuxtPlugin({
  name: 'site-settings',
  setup(nuxtApp) {
    const runtime = useRuntimeLinks()
    nuxtApp.hook('app:mounted', async () => {
      runtime.value = await loadSiteConfig()
    })
  },
})
