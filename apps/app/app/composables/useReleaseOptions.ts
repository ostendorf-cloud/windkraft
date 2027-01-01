// SPDX-License-Identifier: Elastic-2.0

import { nextRelease, parseRelease, versionsOf } from '../utils/releases'

export function releaseChoices(versions: string[], current: string | null, all: string, next: string) {
  const shown = new Set(versions)
  if (current && current !== nextRelease) shown.add(current)
  return [
    { value: '', label: all },
    { value: nextRelease, label: next },
    ...Array.from(shown, (value) => ({ value, label: value })),
  ]
}

export function useReleaseOptions(project: Ref<string | null>) {
  const { t } = useI18n()
  const param = useQueryParam('release')
  const releases = useReleaseListQuery(project)
  const versions = computed(() => versionsOf(releases.items.value))
  const current = computed(() => (project.value && param.value ? parseRelease(param.value) : null))
  const releaseModel = computed({
    get: () => current.value ?? '',
    set: (value: string) => {
      param.value = value || null
    },
  })
  const releaseOptions = computed(() =>
    releaseChoices(versions.value, current.value, t('filters.all'), t('releases.next')),
  )
  return { current, versions, releaseModel, releaseOptions }
}
