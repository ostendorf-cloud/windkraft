// SPDX-License-Identifier: Elastic-2.0

// The pure parts of the quiet hours and the absence in the settings.

/** The quiet hours a person starts with. */
export const defaultQuietHours = { from: '22:00', to: '07:00' }

/** The time zone of this browser, as an IANA name. */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}

/** Whether two values of time fields make quiet hours: both set and different. */
export function isQuietRange(from: string, to: string): boolean {
  return from !== '' && to !== '' && from !== to
}

/** The value of a `datetime-local` field for a time of the API, in the time of the browser. */
export function toLocalInput(value: string | null | undefined): string {
  if (!value) return ''
  const at = new Date(value)
  return new Date(at.getTime() - at.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

/** The time of the API for the value of a `datetime-local` field, or `null` unless it is in the future. */
export function awayFromInput(value: string, now = Date.now()): string | null {
  const at = new Date(value)
  return value !== '' && at.getTime() > now ? at.toISOString() : null
}

/** An absence that is still running. The server refuses to store one that is over. */
export function runningAbsence(value: string | null | undefined, now = Date.now()): string | null {
  return value && new Date(value).getTime() > now ? value : null
}
