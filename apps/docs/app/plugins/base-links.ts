// The duxt layer writes two links of the head as root paths: the Markdown twin of a page
// (`rel="alternate" type="text/markdown"`) and the pointer to `llms.txt` (`rel="describedby"`).
// Below a base path such as /docs they would point at the root of the host. This plugin adds the
// base path to them, on the server and in the browser, so the head the crawler reads and the head
// the browser keeps agree. It changes nothing else and never touches an absolute address.
export default defineNuxtPlugin({
  name: 'base-links',
  setup() {
    const base = useRuntimeConfig().app.baseURL.replace(/\/+$/, '')
    if (base === '') return
    injectHead().hooks.hook('tags:resolve', ({ tags }) => {
      for (const tag of tags) {
        if (tag.tag !== 'link') continue
        const href = tag.props.href
        const twin = tag.props.rel === 'alternate' && tag.props.type === 'text/markdown'
        const pointer = tag.props.rel === 'describedby'
        if (
          (twin || pointer) &&
          typeof href === 'string' &&
          href.startsWith('/') &&
          !href.startsWith(`${base}/`)
        ) {
          tag.props.href = `${base}${href}`
        }
      }
    })
  },
})
