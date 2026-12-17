// The public origin of the documentation site. Canonical links, hreflang, the sitemap and
// llms.txt carry it. This is the one place to change it when the site moves. A build sets
// WINDKRAFT_DOCS_URL to publish the site under another address.
export const siteUrl = process.env.WINDKRAFT_DOCS_URL || 'https://docs.windkraft.dev'
