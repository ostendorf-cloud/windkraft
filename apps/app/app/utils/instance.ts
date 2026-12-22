// SPDX-License-Identifier: Elastic-2.0

// The label an operator gave an installation, such as "stage": how it looks and how it reads in
// the title of the tab. `app/assets/css/app.css` has the colors, and a test checks their contrast.

import type { Schemas } from '@windkraft/api-client'

type InstanceColor = Schemas['InstanceColor']

/** The background and the ink of the badge for each color. The ink is the readable one. */
export const instanceClasses: Record<InstanceColor, string> = {
  gray: 'bg-(--instance-gray) text-(--instance-ink-light)',
  blue: 'bg-(--instance-blue) text-(--instance-ink-light)',
  green: 'bg-(--instance-green) text-(--instance-ink-light)',
  yellow: 'bg-(--instance-yellow) text-(--instance-ink-dark)',
  orange: 'bg-(--instance-orange) text-(--instance-ink-dark)',
  red: 'bg-(--instance-red) text-(--instance-ink-light)',
  purple: 'bg-(--instance-purple) text-(--instance-ink-light)',
}

/** The classes of a color. A color of a newer server that the app does not know is gray. */
export function instanceClass(color: string | null | undefined): string {
  return instanceClasses[color as InstanceColor] ?? instanceClasses.gray
}

/** The title of the tab. The label comes first, because a narrow tab cuts off the end. */
export function documentTitle(
  page: string | undefined,
  app: string,
  label: string | null | undefined,
): string {
  const title = page ? `${page} - ${app}` : app
  return label ? `${label} · ${title}` : title
}
