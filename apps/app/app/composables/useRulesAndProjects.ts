// SPDX-License-Identifier: Elastic-2.0

/**
 * The rules of a person and every project, with the archived ones, so that a rule of one finds its
 * heading. The text of the rules needs both whole: the dialogs that read or write it share their state.
 */
export function useRulesAndProjects() {
  const rules = useOrchestratorRulesQuery()
  const projects = useProjectListQuery(true)

  const loaded = computed(
    () =>
      !!rules.data.value && projects.query.status.value === 'success' && !projects.query.hasNextPage.value,
  )
  const status = computed(() => {
    if (loaded.value) return 'content'
    return rules.status.value === 'error' || projects.query.status.value === 'error' ? 'error' : 'loading'
  })
  const error = computed(() =>
    status.value === 'error' ? (rules.error.value ?? projects.query.error.value) : undefined,
  )

  function retry() {
    void rules.refetch()
    void projects.query.refetch()
  }

  return { rules, projects, loaded, status, error, retry }
}
