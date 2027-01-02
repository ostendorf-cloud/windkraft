// SPDX-License-Identifier: Elastic-2.0

/** The sentence of a forecast, the same in every place, or nothing when there is nothing to say. */
export function usePaceText() {
  const { t } = useI18n()
  const format = useFormat()

  /** `short` leaves out how long before the reset the limit ends. */
  return (
    forecast: Forecast,
    length: LimitWindowName | null,
    { short = false }: { short?: boolean } = {},
  ): string => {
    if (forecast.kind === 'none') return ''
    if (short && forecast.kind === 'lasts') {
      const end = new Date(forecast.resetsAt).toISOString()
      return length === 'week'
        ? t('providers.pace.short.lastsWeek', { date: format.weekdayDate(end) })
        : t('providers.pace.short.lastsFiveHour', { time: format.time(end) })
    }
    if (short && forecast.kind === 'runsOut') {
      const end = new Date(forecast.at).toISOString()
      return length === 'week'
        ? t('providers.pace.short.week', { day: format.weekday(end) })
        : t('providers.pace.short.fiveHour', { time: format.time(end) })
    }
    if (forecast.kind !== 'runsOut') return t(`providers.pace.${forecast.kind}`)
    const at = new Date(forecast.at).toISOString()
    return t(length === 'week' ? 'providers.pace.week' : 'providers.pace.fiveHour', {
      day: format.weekday(at),
      time: format.time(at),
      gap: format.duration((forecast.resetsAt - forecast.at) / 1000, { long: true }),
    })
  }
}
