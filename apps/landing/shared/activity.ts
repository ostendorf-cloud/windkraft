// SPDX-License-Identifier: Elastic-2.0

export interface Activity {
  mergedPullRequests?: number
  repositories?: number
}

export function formatActivityCount(count: number | undefined, locale: string): string {
  if (!Number.isSafeInteger(count) || count === undefined || count <= 0) return ''
  const rounded = count >= 10 ? Math.floor(count / 10) * 10 : count
  return new Intl.NumberFormat(locale).format(rounded) + (count >= 10 ? '+' : '')
}
