// SPDX-License-Identifier: Elastic-2.0
import { productName } from '../../shared/product'

// The own sections of the privacy page, and what the browser stores for the landing page and the
// documentation beyond the block LegalLocalStorage of the UI library. They describe the code as it
// is: a change of what the two sites store changes this text in both languages. The German text is
// the binding one.
interface PrivacySection {
  id: string
  title: string
  paragraphs: readonly string[]
}

type Locale = 'de-DE' | 'en-US'

export const privacySections: Record<Locale, readonly PrivacySection[]> = {
  'de-DE': [
    {
      id: 'scope',
      title: 'Geltungsbereich',
      paragraphs: [
        `Diese Datenschutzerklärung gilt für die Startseite von ${productName} und die Dokumentation.`,
      ],
    },
    {
      id: 'cookies',
      title: 'Cookies',
      paragraphs: [
        'Die Startseite setzt keine Cookies.',
        'Die Dokumentation speichert die Sprache in „duxt_locale“. Wenn Sie in der API-Referenz ein Beispiel für eine Anfrage oder die Ansicht des Anfrageinhalts auswählen, merkt sie sich die Auswahl in „duxt-request-sample“ und „duxt-request-body-view“. Diese drei Cookies gelten ein Jahr.',
      ],
    },
  ],
  'en-US': [
    {
      id: 'scope',
      title: 'Scope',
      paragraphs: [`This privacy policy covers the ${productName} landing page and the documentation.`],
    },
    {
      id: 'cookies',
      title: 'Cookies',
      paragraphs: [
        'The landing page sets no cookies.',
        'The documentation stores the language in "duxt_locale". If you choose a request example or a view of the request body in the API reference, it remembers these choices in "duxt-request-sample" and "duxt-request-body-view". These three cookies last one year.',
      ],
    },
  ],
}

export const browserStorage: Record<Locale, readonly string[]> = {
  'de-DE': [
    'Wenn Sie auf der Startseite eine Installationsart oder eine Variante der Values-Datei auswählen, speichert Ihr Browser die Auswahl im lokalen Speicher unter „windkraft_install_way“ und „windkraft_values_variant“.',
    'Die Dokumentation speichert die Farbdarstellung unter „nuxt-color-mode“, die zuletzt besuchten Seiten unter „duxt:recent-pages“ und geschlossene Hinweise unter „duxt:announcements“. Wenn Sie die Suche öffnen, legt Ihr Browser den Suchindex im lokalen Speicher unter Schlüsseln ab, die mit „content_“ beginnen.',
  ],
  'en-US': [
    'If you choose a way to install or a variant of the values file on the landing page, your browser stores the choice in local storage under "windkraft_install_way" and "windkraft_values_variant".',
    'The documentation stores the color scheme under "nuxt-color-mode", recently visited pages under "duxt:recent-pages" and dismissed notices under "duxt:announcements". When you open search, your browser saves the search index in local storage under keys that start with "content_".',
  ],
}
