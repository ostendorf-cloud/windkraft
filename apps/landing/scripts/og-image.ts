// SPDX-License-Identifier: Elastic-2.0

// `task landing:og-images`: makes the picture for link previews, one for each language.
//
// A link preview wants a picture of 1200 by 630 pixels from the own origin. The picture is the
// top of the screenshot of the web app in the hero, cut to that size and saved as PNG. It needs no
// font and no request to another origin. The files are committed. Run it again after the
// screenshots changed (`task landing:screenshots`).
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import sharp from 'sharp'
import { locales } from '../shared/settings.ts'
import { ogHeight, ogName, ogWidth } from '../shared/og.ts'
import { shotName, shotScales, shotWidth } from '../shared/shots.ts'

const shotsDir = fileURLToPath(new URL('../public/screenshots', import.meta.url))
const outDir = fileURLToPath(new URL('../public/og', import.meta.url))

await mkdir(outDir, { recursive: true })
const scale = shotScales.at(-1) ?? 1
for (const locale of locales) {
  const source = join(shotsDir, shotName('task', locale, 'light', scale))
  const target = join(outDir, ogName(locale))
  // The screenshot has twice the pixels of the size it shows, so the cut stays sharp.
  await sharp(source)
    .resize(ogWidth, ogHeight, { fit: 'cover', position: 'top' })
    .png({ compressionLevel: 9, palette: true })
    .toFile(target)
  console.log(`og-image: ${locale} -> ${target} (from a ${shotWidth * scale} pixel wide screenshot)`)
}
