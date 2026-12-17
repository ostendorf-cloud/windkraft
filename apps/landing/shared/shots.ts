// The screenshots of the web app in the hero. `task landing:screenshots` writes them into
// public/screenshots, named task-<locale>-<theme>-<width>.webp. Every picture shows the same view
// at 1280 by 800 pixels, once in the size of the page and once at twice that, for screens with
// more pixels. They are plain files of the site and not part of the bundle, so the browser loads
// the ones the page shows and no other.

export const shotWidth = 1280
export const shotHeight = 800
export const shotScales = [1, 2] as const
export const themes = ['light', 'dark'] as const
export type Theme = (typeof themes)[number]
export const shotDirectory = 'screenshots'

export interface Shot {
  /** The address of the normal size, for the `src` attribute and for link previews. */
  src: string
  /** The sizes the browser may choose from. */
  srcset: string
}

export function shotName(locale: string, theme: Theme, scale: number): string {
  return `task-${locale}-${theme}-${shotWidth * scale}.webp`
}

const address = (locale: string, theme: Theme, scale: number) =>
  `/${shotDirectory}/${shotName(locale, theme, scale)}`

/** The pictures of one locale, in both themes. */
export function shotsFor(locale: string): Record<Theme, Shot> {
  const one = (theme: Theme): Shot => ({
    src: address(locale, theme, 1),
    srcset: shotScales.map((scale) => `${address(locale, theme, scale)} ${shotWidth * scale}w`).join(', '),
  })
  return { light: one('light'), dark: one('dark') }
}
