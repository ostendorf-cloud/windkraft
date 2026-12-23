// SPDX-License-Identifier: Elastic-2.0

/**
 * The period and the filters of the pages under Activity. They live in the URL, so that a reload and a
 * shared link show the same page, and every view reads the same ones.
 */
export function useActivityFilters() {
  const now = ref(new Date())
  const defaultDay = isoDay(now.value)
  const rangeParam = useQueryParam('range')
  const fromParam = useQueryParam('from')
  const toParam = useQueryParam('to')
  const projectParam = useQueryParam('project')
  const accountParam = useQueryParam('account')
  const runnerParam = useQueryParam('runner')

  const preset = computed<ActivityPreset>(() =>
    isActivityPreset(rangeParam.value) ? rangeParam.value : defaultActivityPreset,
  )
  const presetValue = computed({
    get: () => preset.value as string,
    set: (value: string) => {
      now.value = new Date()
      rangeParam.value = value === defaultActivityPreset ? null : value
    },
  })
  const from = computed({
    get: () => fromParam.value ?? defaultDay,
    set: (value: string) => (fromParam.value = value === defaultDay ? null : value),
  })
  const to = computed({
    get: () => toParam.value ?? defaultDay,
    set: (value: string) => (toParam.value = value === defaultDay ? null : value),
  })
  const projectValue = computed({
    get: () => projectParam.value ?? '',
    set: (value: string) => (projectParam.value = value || null),
  })
  const accountValue = computed({
    get: () => accountParam.value ?? '',
    set: (value: string) => (accountParam.value = value || null),
  })
  const runnerValue = computed({
    get: () => runnerParam.value ?? '',
    set: (value: string) => (runnerParam.value = value || null),
  })

  const range = computed<ActivityRange | null>(() =>
    preset.value === 'custom'
      ? activityRange({ from: from.value, to: to.value }, now.value)
      : activityRange({ preset: preset.value }, now.value),
  )
  const report = computed(() => ({
    ...(range.value ?? { from: '', to: '', bucket: '1h' as const }),
    project: projectParam.value,
    account: accountParam.value,
    runner: runnerParam.value,
  }))

  return {
    now,
    preset,
    presetValue,
    from,
    to,
    projectValue,
    accountValue,
    runnerValue,
    projectParam,
    accountParam,
    runnerParam,
    range,
    report,
  }
}

export type ActivityFilters = ReturnType<typeof useActivityFilters>
