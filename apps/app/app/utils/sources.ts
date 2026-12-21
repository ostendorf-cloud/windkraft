// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

/** What the form of a source holds. The lists are text: one entry per line or separated by commas. */
export interface SourceValues {
  kind: Schemas['SourceKind']
  name: string
  repository: string
  team_id: string
  linear_project_id: string
  project_id: string
  start_labels: string
  start_authors: string
  enabled: boolean
}

const repositoryPattern = /^[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9._-]+$/
const linearIdPattern = /^[A-Za-z0-9_-]{1,100}$/

/** Entries of a list the person typed: split at commas and line breaks, trimmed, without duplicates. */
export function splitList(text: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of text.split(/[\n,]/)) {
    const item = part.trim()
    const key = item.toLowerCase()
    if (item === '' || seen.has(key)) continue
    seen.add(key)
    out.push(item)
  }
  return out
}

export function blankSource(kind: Schemas['SourceKind'] = 'github'): SourceValues {
  return {
    kind,
    name: '',
    repository: '',
    team_id: '',
    linear_project_id: '',
    project_id: '',
    start_labels: '',
    start_authors: '',
    enabled: true,
  }
}

export function sourceValues(source: Schemas['Source']): SourceValues {
  return {
    kind: source.kind,
    name: source.name,
    repository: source.repository ?? '',
    team_id: source.team_id ?? '',
    linear_project_id: source.linear_project_id ?? '',
    project_id: source.project_id,
    start_labels: source.start_labels.join('\n'),
    start_authors: source.start_authors.join('\n'),
    enabled: source.enabled,
  }
}

export function validateSource(values: SourceValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 100) errors.name = 'errors.field.too_long'
  if (values.kind === 'github') {
    const repository = values.repository.trim()
    if (repository === '') errors.repository = 'errors.field.required'
    else if (!repositoryPattern.test(repository)) errors.repository = 'errors.field.invalid_format'
  } else {
    const team = values.team_id.trim()
    if (team === '') errors.team_id = 'errors.field.required'
    else if (!linearIdPattern.test(team)) errors.team_id = 'errors.field.invalid_format'
    const project = values.linear_project_id.trim()
    if (project !== '' && !linearIdPattern.test(project))
      errors.linear_project_id = 'errors.field.invalid_format'
  }
  // A Linear source has no repository to find the project by, so the person chooses one.
  if (values.kind === 'linear' && values.project_id === '') errors.project_id = 'errors.field.required'
  if (splitList(values.start_labels).length > 50) errors.start_labels = 'errors.field.too_long'
  if (splitList(values.start_authors).length > 50) errors.start_authors = 'errors.field.too_long'
  return errors
}

/** The body of a new source. A GitHub source without a project goes to the project of its repository. */
export function sourceBody(values: SourceValues): Schemas['SourceCreate'] {
  const body: Schemas['SourceCreate'] = {
    kind: values.kind,
    name: values.name.trim(),
    start_labels: splitList(values.start_labels),
    start_authors: splitList(values.start_authors),
    enabled: values.enabled,
  }
  if (values.project_id !== '') body.project_id = values.project_id
  if (values.kind === 'github') {
    body.repository = values.repository.trim()
  } else {
    body.team_id = values.team_id.trim()
    if (values.linear_project_id.trim() !== '') body.linear_project_id = values.linear_project_id.trim()
  }
  return body
}

/** The changes of an existing source. The kind never changes. */
export function sourceChanges(values: SourceValues): Schemas['SourceUpdate'] {
  const { kind: _kind, ...rest } = sourceBody(values)
  const changes: Schemas['SourceUpdate'] = { ...rest }
  // An empty field takes the narrowing away.
  if (values.kind === 'linear') changes.linear_project_id = values.linear_project_id.trim() || null
  return changes
}

/** A link from an issue is shown only when it is a web address. */
export function safeIssueUrl(url: string): string | null {
  try {
    const parsed = new URL(url)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:' ? parsed.href : null
  } catch {
    return null
  }
}
