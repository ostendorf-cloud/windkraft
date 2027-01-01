// SPDX-License-Identifier: Elastic-2.0

export function useTimeRange<T extends string>(
  valid: (value: string | null) => value is T,
  fallback: T,
  refresh?: () => void,
) {
  const range = useQueryParam('range')
  const preset = computed(() => (valid(range.value) ? range.value : fallback))
  const presetValue = computed({
    get: (): string => preset.value,
    set: (value: string) => {
      if (!valid(value)) return
      refresh?.()
      range.value = value === fallback ? null : value
    },
  })
  return { preset, presetValue }
}

export function useCustomTimeRange<T extends string>(
  valid: (value: string | null) => value is T,
  fallback: T,
  days: number,
) {
  const now = ref(new Date())
  const defaults = lastDays(now.value, days)
  function dateParam(key: 'from' | 'to') {
    const param = useQueryParam(key)
    return computed({
      get: () => param.value ?? defaults[key],
      set: (value: string) => {
        param.value = value === defaults[key] ? null : value
      },
    })
  }
  return {
    ...useTimeRange(valid, fallback, () => {
      now.value = new Date()
    }),
    now,
    from: dateParam('from'),
    to: dateParam('to'),
  }
}
