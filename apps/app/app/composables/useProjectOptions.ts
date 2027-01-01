// SPDX-License-Identifier: Elastic-2.0

export function projectChoices(
  items: readonly { id: string; name: string }[],
  empty?: string,
  selected?: string | null,
  name?: string | null,
) {
  const options = items.map(({ id, name }) => ({ value: id, label: name }))
  if (empty !== undefined) options.unshift({ value: '', label: empty })
  if (selected && !options.some((option) => option.value === selected))
    options.push({ value: selected, label: name ?? selected })
  return options
}

export function useProjectOptions(
  selected: Ref<string | null>,
  empty?: () => string,
  knownName?: () => string | undefined,
) {
  const projects = useProjectListQuery(false)
  const { items, query } = projects
  const listed = computed(() => items.value.find((item) => item.id === selected.value))
  // A later cursor page can still contain the selection.
  const lookup = computed(() =>
    !listed.value &&
    !knownName?.() &&
    query.status.value === 'success' &&
    query.asyncStatus.value === 'idle' &&
    !query.hasNextPage.value
      ? selected.value
      : null,
  )
  const unlisted = useProjectQuery(lookup)
  const resolved = computed(
    () => listed.value ?? (unlisted.data.value?.id === selected.value ? unlisted.data.value : undefined),
  )
  const projectName = computed(
    () => listed.value?.name ?? knownName?.() ?? resolved.value?.name ?? selected.value ?? '',
  )
  const projectOptions = computed(() =>
    projectChoices(
      items.value,
      empty?.(),
      query.hasNextPage.value ? null : selected.value,
      projectName.value,
    ),
  )
  return { projects, projectOptions, projectName, resolved, lookup, unlisted }
}
