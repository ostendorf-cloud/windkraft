// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  blankSource,
  safeIssueUrl,
  sourceBody,
  sourceChanges,
  sourceValues,
  splitList,
  validateSource,
  type SourceValues,
} from '../app/utils/sources'

const github: SourceValues = {
  ...blankSource('github'),
  name: ' Shop issues ',
  repository: 'example/shop-api',
  start_labels: 'windkraft, Bug\nwindkraft',
  start_authors: 'octocat',
}

describe('splitList', () => {
  it('splits at commas and line breaks and drops empty entries and duplicates', () => {
    expect(splitList(' a, b\n\nA ,c, ')).toEqual(['a', 'b', 'c'])
    expect(splitList('')).toEqual([])
  })
})

describe('validateSource', () => {
  it('accepts a complete GitHub source', () => {
    expect(validateSource(github)).toEqual({})
  })

  it.each(['', 'owner', 'a/b/c', 'https://github.com/a/b', 'a b/c'])(
    'refuses the repository %j',
    (repository) => {
      expect(validateSource({ ...github, repository }).repository).toBeDefined()
    },
  )

  it('needs a name', () => {
    expect(validateSource({ ...github, name: ' ' }).name).toBe('errors.field.required')
  })

  it('needs a team and a project for Linear', () => {
    const linear = { ...blankSource('linear'), name: 'Eng' }
    expect(validateSource(linear)).toMatchObject({
      team_id: 'errors.field.required',
      project_id: 'errors.field.required',
    })
    expect(validateSource({ ...linear, team_id: 'team-1', project_id: 'p1' })).toEqual({})
    expect(validateSource({ ...linear, team_id: 'team 1', project_id: 'p1' }).team_id).toBeDefined()
    expect(
      validateSource({ ...linear, team_id: 't', project_id: 'p1', linear_project_id: 'bad id' })
        .linear_project_id,
    ).toBeDefined()
  })

  it('refuses more than 50 labels', () => {
    const many = Array.from({ length: 51 }, (_, i) => `l${i}`).join(',')
    expect(validateSource({ ...github, start_labels: many }).start_labels).toBe('errors.field.too_long')
  })
})

describe('sourceBody', () => {
  it('sends only what its kind has', () => {
    expect(sourceBody(github)).toEqual({
      kind: 'github',
      name: 'Shop issues',
      repository: 'example/shop-api',
      start_labels: ['windkraft', 'Bug'],
      start_authors: ['octocat'],
      enabled: true,
    })
    expect(
      sourceBody({
        ...blankSource('linear'),
        name: 'Eng',
        team_id: ' t1 ',
        project_id: 'p1',
        linear_project_id: '',
      }),
    ).toEqual({
      kind: 'linear',
      name: 'Eng',
      team_id: 't1',
      project_id: 'p1',
      start_labels: [],
      start_authors: [],
      enabled: true,
    })
  })

  it('leaves the project to the server for GitHub', () => {
    expect(sourceBody(github)).not.toHaveProperty('project_id')
  })
})

describe('sourceChanges', () => {
  it('never sends the kind, and clears the Linear project when it is empty', () => {
    const changes = sourceChanges({
      ...blankSource('linear'),
      name: 'Eng',
      team_id: 't',
      project_id: 'p',
      linear_project_id: '',
    })
    expect(changes).not.toHaveProperty('kind')
    expect(changes.linear_project_id).toBeNull()
  })
})

describe('sourceValues', () => {
  it('turns a source into the text of the form', () => {
    const source: Schemas['Source'] = {
      id: 'a',
      kind: 'github',
      name: 'Shop',
      repository: 'example/shop',
      team_id: null,
      linear_project_id: null,
      project_id: 'p',
      start_labels: ['x', 'y'],
      start_authors: [],
      enabled: false,
      reconciled_at: null,
      created_at: '2026-12-01T10:00:00Z',
      updated_at: '2026-12-01T10:00:00Z',
    }
    expect(sourceValues(source)).toMatchObject({
      repository: 'example/shop',
      start_labels: 'x\ny',
      enabled: false,
      project_id: 'p',
    })
  })
})

describe('safeIssueUrl', () => {
  it('links web addresses only', () => {
    expect(safeIssueUrl('https://github.com/a/b/issues/1')).toBe('https://github.com/a/b/issues/1')
    expect(safeIssueUrl('javascript:alert(1)')).toBeNull()
    expect(safeIssueUrl('data:text/html,x')).toBeNull()
    expect(safeIssueUrl('nonsense')).toBeNull()
  })
})
