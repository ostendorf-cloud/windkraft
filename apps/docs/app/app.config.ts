// Everything the theme shows is data. The pages come from the docs folder at the root of the
// repository, German pages from docs/de, the API reference from api/openapi.yaml.
export default defineAppConfig({
  duxt: {
    title: 'windkraft',
    organization: { name: 'windkraft', url: 'https://windkraft.dev' },
    logo: {
      src: '/wordmark.svg',
      srcDark: '/wordmark-dark.svg',
      alt: 'windkraft',
    },
    locales: ['en-US', 'de-DE'],
    sourceOptions: { defaultLocale: 'en-US' },
    sources: [
      {
        path: 'docs',
        locales: ['en-US', { locale: 'de-DE', path: 'docs/de' }],
        // The build reads no git history, so a build in a container and one in a checkout agree.
        history: false,
        generated: [{ type: 'openapi', path: 'api/openapi.yaml', label: 'API' }],
      },
    ],
    sections: [
      {
        label: { 'en-US': 'Getting started', 'de-DE': 'Erste Schritte' },
        to: '/getting-started',
        icon: 'lucide:rocket',
      },
      { label: { 'en-US': 'Guides', 'de-DE': 'Anleitungen' }, to: '/guides', icon: 'lucide:book-open' },
      { label: { 'en-US': 'Concepts', 'de-DE': 'Konzepte' }, to: '/concepts', icon: 'lucide:lightbulb' },
      { label: { 'en-US': 'Reference', 'de-DE': 'Referenz' }, to: '/reference', icon: 'lucide:list' },
      { label: { 'en-US': 'Operations', 'de-DE': 'Betrieb' }, to: '/operations', icon: 'lucide:server' },
    ],
    navigation: [
      {
        label: { 'en-US': 'Docs', 'de-DE': 'Doku' },
        to: '/getting-started',
        icon: 'lucide:book-open-text',
      },
    ],
    landing: {
      headline: 'windkraft',
      description: {
        'en-US':
          'Work on tasks with coding agents, unattended. The documentation for people who run it and use it.',
        'de-DE':
          'Aufgaben mit Coding-Agenten bearbeiten, ohne Aufsicht. Die Dokumentation für alle, die windkraft betreiben und nutzen.',
      },
      preview: { to: '/getting-started' },
      actions: [
        {
          label: { 'en-US': 'Get started', 'de-DE': 'Erste Schritte' },
          to: '/getting-started',
          icon: 'lucide:arrow-right',
        },
      ],
    },
    // No tracking: the page feedback row needs a collector, so it is off.
    feedback: false,
  },
})
