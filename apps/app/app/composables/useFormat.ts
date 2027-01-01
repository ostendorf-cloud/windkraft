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

  function time(value: string | null | undefined): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, { timeStyle: 'short' }).format(new Date(value))
  }

  /** The day of the week and the time, for a moment within the next days. */
  function dayTime(value: string | null | undefined): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, {
      weekday: 'long',
      hour: '2-digit',
      minute: '2-digit',
    }).format(new Date(value))
  }

  /** The day of the week with the day and the month, such as "Wednesday, January 6". */
  function weekdayDate(value: string | null | undefined): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, { weekday: 'long', day: 'numeric', month: 'long' }).format(
      new Date(value),
    )
  }

  /** The day of the week in full. */
  function weekday(value: string | null | undefined): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, { weekday: 'long' }).format(new Date(value))
  }

  function date(value: string | null | undefined, timeZone?: string): string {
    if (!value) return ''
    return new Intl.DateTimeFormat(locale.value, {
      timeZone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }).format(new Date(value))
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

  /**
   * A length of time in its largest whole unit: days, hours, minutes or seconds. `long` writes the unit in
   * full, for a sentence, `short` abbreviates it, as in "12 min".
   */
  function duration(seconds: number, options: { long?: boolean; short?: boolean } = {}): string {
    const units = [
      ['day', 86400],
      ['hour', 3600],
      ['minute', 60],
    ] as const
    const [unit, size] = units.find(([, limit]) => seconds >= limit) ?? (['second', 1] as const)
    return new Intl.NumberFormat(locale.value, {
      style: 'unit',
      unit,
      unitDisplay: options.long ? 'long' : options.short ? 'short' : 'narrow',
      maximumFractionDigits: 0,
    }).format(Math.floor(seconds / size))
  }

  /** A number of whole minutes with the unit in full. */
  function minutes(value: number): string {
    return new Intl.NumberFormat(locale.value, {
      style: 'unit',
      unit: 'minute',
      unitDisplay: 'long',
    }).format(value)
  }

  /** A size in gigabytes with one digit after the point when it is small. */
  function gigabytes(value: number): string {
    return new Intl.NumberFormat(locale.value, {
      style: 'unit',
      unit: 'gigabyte',
      maximumFractionDigits: value < 10 ? 1 : 0,
    }).format(value)
  }

  /** A percentage given as a number from 0 to 100. */
  function percent(value: number): string {
    return new Intl.NumberFormat(locale.value, {
      style: 'unit',
      unit: 'percent',
      maximumFractionDigits: 0,
    }).format(value)
  }

  /** A large number short: 1.2M, 340K. Used on the axis of a chart. */
  function compact(value: number): string {
    return new Intl.NumberFormat(locale.value, { notation: 'compact', maximumFractionDigits: 1 }).format(
      value,
    )
  }

  /** A share from 0 to 100 with one digit after the point when it is small. */
  function share(value: number): string {
    return new Intl.NumberFormat(locale.value, {
      style: 'unit',
      unit: 'percent',
      maximumFractionDigits: value < 10 ? 1 : 0,
    }).format(value)
  }

  /** A change in percentage points with its sign and one digit, without one for no change. */
  function points(value: number): string {
    return new Intl.NumberFormat(locale.value, {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
      signDisplay: 'exceptZero',
    }).format(value)
  }

  /** A share of 0 to 1 as the API gives it, in percent. */
  function ratio(value: number): string {
    return share(value * 100)
  }

  return {
    points,
    ratio,
    dateTime,
    time,
    weekday,
    weekdayDate,
    dayTime,
    date,
    relative,
    number,
    bytes,
    cost,
    duration,
    minutes,
    gigabytes,
    percent,
    compact,
    share,
  }
}
