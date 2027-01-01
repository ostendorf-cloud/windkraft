// SPDX-License-Identifier: Elastic-2.0

/**
 * The period and the filters of the pages under Activity. They live in the URL, so that a reload and a
 * shared link show the same page, and every view reads the same ones.
 */
export function useActivityFilters() {
  const { now, preset, presetValue, from, to } = useCustomTimeRange(
    isActivityPreset,
    defaultActivityPreset,
    1,
  )
  const projectParam = useQueryParam('project')
  const accountParam = useQueryParam('account')
  const runnerParam = useQueryParam('runner')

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
