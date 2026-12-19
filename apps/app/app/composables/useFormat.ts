// SPDX-License-Identifier: Elastic-2.0

/** Dates, times and numbers through `Intl` with the active locale. */
export function useFormat() {
  const { locale } = useI18n()

  function dateTime(value: string | null | undefined): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(
      new Date(value),
    )
  }

  function relative(value: string | null | undefined, now: number = Date.now()): string {
    if (!value) return ''
    const seconds = Math.round((new Date(value).getTime() - now) / 1000)
    const formatter = new Intl.RelativeTimeFormat(locale.value, { numeric: 'auto' })
    const units: [Intl.RelativeTimeFormatUnit, number][] = [
      ['day', 86400],
      ['hour', 3600],
      ['minute', 60],
    ]
    for (const [unit, size] of units) {
      if (Math.abs(seconds) >= size) return formatter.format(Math.round(seconds / size), unit)
    }
    return formatter.format(seconds, 'second')
  }

  function number(value: number): string {
    return new Intl.NumberFormat(locale.value).format(value)
  }

  /** A size in bytes, in the unit that fits: byte, kilobyte or megabyte. */
  function bytes(value: number): string {
    const units = [
      ['megabyte', 1024 * 1024],
      ['kilobyte', 1024],
    ] as const
    const [unit, size] = units.find(([, limit]) => value >= limit) ?? (['byte', 1] as const)
    return new Intl.NumberFormat(locale.value, { style: 'unit', unit, maximumFractionDigits: 1 }).format(
      value / size,
    )
  }

  /** An amount in US dollars. A small amount gets more digits, so it does not show as zero. */
  function cost(usd: number): string {
    const digits = usd > 0 && usd < 0.01 ? 4 : 2
    return new Intl.NumberFormat(locale.value, {
      style: 'currency',
      currency: 'USD',
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }).format(usd)
  }

  return { dateTime, relative, number, bytes, cost }
}
