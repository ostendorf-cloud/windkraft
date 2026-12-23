// SPDX-License-Identifier: Elastic-2.0

/** The sentence of a forecast, the same in every place, or nothing when there is nothing to say. */
export function usePaceText() {
  const { t } = useI18n()
  const format = useFormat()

  return (forecast: Forecast, length: LimitWindowName | null): string => {
    if (forecast.kind === 'none') return ''
    if (forecast.kind !== 'runsOut') return t(`providers.pace.${forecast.kind}`)
    const at = new Date(forecast.at).toISOString()
    return t(length === 'week' ? 'providers.pace.week' : 'providers.pace.fiveHour', {
      day: format.weekday(at),
      time: format.time(at),
      gap: format.duration((forecast.resetsAt - forecast.at) / 1000, { long: true }),
    })
  }
}
