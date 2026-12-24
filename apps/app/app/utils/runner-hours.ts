// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'
import { browserTimeZone } from './notification-preferences'

// The hours in which a runner takes work: their texts and their form. The rule itself is the server's.

type Hours = Schemas['RunnerHours']
type Day = Schemas['RunnerHoursDay']

export const weekDays: readonly Day[] = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']
export const maxWindows = 20

export interface WindowValues {
  days: Day[]
  from: string
  to: string
}

export interface HoursValues {
  /** Whether the runner takes work only at certain hours. */
  on: boolean
  timeZone: string
  windows: WindowValues[]
}

export function newWindow(): WindowValues {
  return { days: ['mon', 'tue', 'wed', 'thu', 'fri'], from: '18:00', to: '23:00' }
}

/** The form of the hours. Without stored hours it proposes the time zone of the browser. */
export function hoursValues(hours: Hours | null | undefined, zone: string = browserTimeZone()): HoursValues {
  return {
    on: !!hours,
    timeZone: hours?.time_zone ?? zone,
    windows: hours?.windows.map((w) => ({ days: [...w.days], from: w.from, to: w.to })) ?? [newWindow()],
  }
}

/** `null` removes the hours of a runner. */
export function hoursBody(values: HoursValues): Hours | null {
  if (!values.on) return null
  return {
    time_zone: values.timeZone.trim(),
    windows: values.windows.map((w) => ({
      days: weekDays.filter((day) => w.days.includes(day)),
      from: w.from,
      to: w.to,
    })),
  }
}

const time = /^([01]\d|2[0-3]):[0-5]\d$/

/** The errors have the names of the fields the server names. */
export function validateHours(values: HoursValues): FormErrors {
  const errors: FormErrors = {}
  if (!values.on) return errors
  if (values.timeZone.trim() === '') errors['hours.time_zone'] = 'errors.field.required'
  values.windows.forEach((w, i) => {
    if (w.days.length === 0) errors[`hours.windows[${i}].days`] = 'errors.field.required'
    for (const end of ['from', 'to'] as const) {
      if (!time.test(w[end])) errors[`hours.windows[${i}].${end}`] = 'errors.field.invalid_format'
    }
  })
  return errors
}

/** The short name of a weekday in a language. */
export function dayName(day: Day, locale: string): string {
  // 2026-03-02 is a Monday.
  const date = new Date(Date.UTC(2026, 2, 2 + weekDays.indexOf(day)))
  return new Intl.DateTimeFormat(locale, { weekday: 'short', timeZone: 'UTC' }).format(date)
}

/** One window as a line, such as `Mon–Fri 18:00–23:00`. Three or more days in a row are a range. */
export function windowText(window: Hours['windows'][number], locale: string): string {
  const parts: string[] = []
  for (let i = 0; i < weekDays.length; i++) {
    if (!window.days.includes(weekDays[i]!)) continue
    let last = i
    while (last + 1 < weekDays.length && window.days.includes(weekDays[last + 1]!)) last++
    if (last - i >= 2) {
      parts.push(`${dayName(weekDays[i]!, locale)}–${dayName(weekDays[last]!, locale)}`)
      i = last
    } else {
      parts.push(dayName(weekDays[i]!, locale))
    }
  }
  return `${parts.join(', ')} ${window.from}–${window.to}`
}
