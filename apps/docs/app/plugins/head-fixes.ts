// SPDX-License-Identifier: Elastic-2.0

// Two corrections of the head that the duxt layer writes. They run on the server and in the browser,
// so the head the crawler reads and the head the browser keeps agree. Both leave every other tag as
// it is.
//
// 1. The layer writes the Markdown twin of a page (`rel="alternate" type="text/markdown"`) and the
//    pointer to `llms.txt` (`rel="describedby"`) as root paths. Below a base path such as /docs they
//    would point at the root of the host, so the base path is added.
// 2. The German pages of the API reference are generated from the English contract and say
//    `noindex`. A page that points to a page that says `noindex` as its German version tells a
//    search engine to prefer a page that it must not index, so the pages of the API reference have
//    no alternate link to German. The sitemap has none either.
export default defineNuxtPlugin({
  name: 'head-fixes',
  setup() {
    const base = useRuntimeConfig().app.baseURL.replace(/\/+$/, '')
    const route = useRoute()
    injectHead().hooks.hook('tags:resolve', ({ tags }) => {
      const reference = /^\/(?:[a-z]{2}-[A-Z]{2}\/)?api(?:\/|$)/.test(route.path)
      for (let index = tags.length - 1; index >= 0; index--) {
        const tag = tags[index]
        if (!tag || tag.tag !== 'link') continue
        const props = tag.props
        const href = props.href
        if (
          reference &&
          props.rel === 'alternate' &&
          (props.hreflang === 'de-DE' || props.hreflang === 'de')
        ) {
          tags.splice(index, 1)
          continue
        }
        const twin = props.rel === 'alternate' && props.type === 'text/markdown'
        const pointer = props.rel === 'describedby'
        if (
          base !== '' &&
          (twin || pointer) &&
          typeof href === 'string' &&
          href.startsWith('/') &&
          !href.startsWith(`${base}/`)
        ) {
          props.href = `${base}${href}`
        }
      }
    })
  },
})
