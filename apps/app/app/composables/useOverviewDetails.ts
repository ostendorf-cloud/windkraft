// SPDX-License-Identifier: Elastic-2.0

export const overviewDetails = ['totals', 'accounts', 'runners'] as const
export type OverviewDetailsPart = (typeof overviewDetails)[number]

/**
 * The details behind the numbers of the overview, in the URL as `details`. An older link that names only a
 * range or the compact mode opens the accounts, as these two belong to the details now.
 */
export function useOverviewDetails() {
  const route = useRoute()
  const param = useQueryParam('details')
  const range = useQueryParam('range')
  const compact = useQueryParam('compact')
  const task = useQueryParam('task')
  const proposal = useQueryParam('proposal')

  const part = computed<OverviewDetailsPart | null>(() => {
    const named = overviewDetails.find((value) => value === param.value)
    if (named) return named
    if (task.value || proposal.value) return null
    return isOverviewRange(range.value) || compact.value === '1' ? 'accounts' : null
  })
  const to = (value: OverviewDetailsPart) => ({
    query: { ...route.query, task: undefined, proposal: undefined, details: value },
  })
  return { part, to, param }
}
