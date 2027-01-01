// SPDX-License-Identifier: Elastic-2.0

import { ApiError, type Schemas } from '@windkraft/api-client'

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
  const absent = computed(() => {
    const error = unlisted.error.value
    return error instanceof ApiError && error.status === 404
  })
  const found = computed(() => {
    if (listed.value) return listed.value
    const project = unlisted.data.value
    return !absent.value && project?.id === selected.value ? project : undefined
  })
  // The last answer for the selection outlives a refresh of the list, also a failed one.
  const answer = shallowRef<{ id: string; project: Schemas['Project'] | null }>()
  watch(
    [selected, found, () => lookup.value && absent.value && unlisted.asyncStatus.value === 'idle'],
    ([id, project, gone]) => {
      if (id && project) answer.value = { id, project }
      else if (id && gone) answer.value = { id, project: null }
    },
    { immediate: true },
  )
  const kept = computed(() => (answer.value?.id === selected.value ? answer.value : undefined))
  const resolved = computed(() => found.value ?? kept.value?.project ?? undefined)
  const missing = computed(() => !found.value && kept.value?.project === null)
  const projectName = computed(
    () => listed.value?.name ?? knownName?.() ?? resolved.value?.name ?? selected.value ?? '',
  )
  const projectOptions = computed(() =>
    projectChoices(items.value, empty?.(), selected.value, projectName.value),
  )
  return { projects, projectOptions, projectName, resolved, missing, lookup, unlisted }
}
