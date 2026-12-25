// SPDX-License-Identifier: Elastic-2.0

/**
 * The usage of one range split by one dimension, as entries. A range of up to 31 days reads the series, a
 * longer one the daily report: the page does not care which. `group` is empty for no split.
 */
export function useUsageSection(
  range: MaybeRefOrGetter<UsageRange | null>,
  filters: MaybeRefOrGetter<UsageFilters>,
  group: string,
) {
  const series = useUsageSeriesQuery(
    () => {
      const r = toValue(range)
      return {
        from: r?.from ?? '',
        to: r?.to ?? '',
        bucket: r?.kind === 'series' ? r.bucket : '1d',
        group,
        ...toValue(filters),
      }
    },
    () => toValue(range)?.kind === 'series',
  )
  const report = useUsageQuery(
    () => {
      const r = toValue(range)
      return { from: r?.from ?? '', to: r?.to ?? '', group, ...toValue(filters) }
    },
    () => toValue(range)?.kind === 'report',
  )
  const active = computed(() => (toValue(range)?.kind === 'report' ? report : series))
  const entries = computed<UsageEntry[]>(() => {
    const kind = toValue(range)?.kind
    if (kind === 'series' && series.data.value) return entriesOfSeries(series.data.value)
    if (kind === 'report' && report.data.value) return entriesOfReport(report.data.value)
    return []
  })
  const data = computed(() => (toValue(range)?.kind === 'report' ? report.data.value : series.data.value))
  const totals = computed(() =>
    data.value
      ? {
          sums: data.value.totals,
          merged: data.value.merged_pull_requests,
          changes: data.value.merged_changes,
        }
      : null,
  )
  return {
    entries,
    totals,
    /** The sums of each key of the split, as the server adds them up. */
    groups: computed(() => data.value?.groups ?? []),
    /** These three come only without a split. */
    previous: computed(() => data.value?.previous ?? null),
    averages: computed(() => data.value?.averages ?? null),
    failedOrRepeated: computed(() => data.value?.failed_or_repeated ?? null),
    status: computed(() => active.value.status.value),
    error: computed(() => active.value.error.value),
    hasData: computed(() => totals.value !== null),
    refetch: () => active.value.refetch(),
  }
}
