// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { systemCommentView } from '../app/utils/system-comment'

const has =
  (...keys: string[]) =>
  (key: string) =>
    keys.includes(key)

describe('systemCommentView', () => {
  it('shows why a run was interrupted', () => {
    const view = systemCommentView(
      { kind: 'system', code: 'run_interrupted', body: 'the runner shut down' },
      (key) => key === 'task.systemComment.run_interrupted',
    )
    expect(view).toEqual({ key: 'task.systemComment.run_interrupted', detail: 'the runner shut down' })
  })

  it('says why no run could start, with the size below', () => {
    const view = systemCommentView(
      {
        kind: 'system',
        code: 'needs_attention.brief_too_large',
        body: 'The start frame of the run has 2100378 bytes.',
      },
      has('task.attention.brief_too_large'),
    )
    expect(view).toEqual({
      key: 'task.attention.brief_too_large',
      detail: 'The start frame of the run has 2100378 bytes.',
    })
  })

  it('shows the count of a return for a conflict below the sentence', () => {
    const view = systemCommentView(
      { kind: 'system', code: 'conflict_return', body: '2/10' },
      has('task.systemComment.conflict_return'),
    )
    expect(view).toEqual({ key: 'task.systemComment.conflict_return', detail: '2/10' })
  })

  it('shows the count of a return without a change of the task below the sentence', () => {
    const view = systemCommentView(
      { kind: 'system', code: 'unchanged_return', body: '2/10' },
      has('task.systemComment.unchanged_return'),
    )
    expect(view).toEqual({ key: 'task.systemComment.unchanged_return', detail: '2/10' })
  })

  it('shows the body for a comment that is not a system comment, and for no code', () => {
    expect(systemCommentView({ kind: 'comment', code: 'run_repeated', body: 'x' }, () => true)).toEqual({
      key: null,
      detail: null,
    })
    expect(systemCommentView({ kind: 'system', body: 'x' }, () => true)).toEqual({ key: null, detail: null })
    expect(systemCommentView({ kind: 'system', code: null, body: 'x' }, () => true)).toEqual({
      key: null,
      detail: null,
    })
  })

  it('shows the body for a code the app does not know', () => {
    expect(systemCommentView({ kind: 'system', code: 'a_future_code', body: 'x' }, has())).toEqual({
      key: null,
      detail: null,
    })
  })

  it('has a sentence and, for a code with a detail, the detail of the server below it', () => {
    const known = has('task.systemComment.run_repeated', 'task.systemComment.usage_limit')
    expect(systemCommentView({ kind: 'system', code: 'run_repeated', body: 'Exit code 2' }, known)).toEqual({
      key: 'task.systemComment.run_repeated',
      detail: 'Exit code 2',
    })
    // The body of a fixed sentence is not repeated.
    expect(
      systemCommentView({ kind: 'system', code: 'usage_limit', body: 'The run stopped.' }, known),
    ).toEqual({
      key: 'task.systemComment.usage_limit',
      detail: null,
    })
    expect(systemCommentView({ kind: 'system', code: 'run_repeated', body: '  ' }, known).detail).toBeNull()
    // A released runner has a sentence of its own: the body of the server is not shown below it.
    expect(
      systemCommentView(
        { kind: 'system', code: 'runner_released', body: 'The runner of the task is gone.' },
        has('task.systemComment.runner_released'),
      ),
    ).toEqual({ key: 'task.systemComment.runner_released', detail: null })
  })

  it.each(['approval_kept', 'approval_outdated'])('has a sentence of its own for %s', (code) => {
    expect(
      systemCommentView(
        { kind: 'system', code, body: 'Review keeps its approval.' },
        has(`task.systemComment.${code}`),
      ),
    ).toEqual({ key: `task.systemComment.${code}`, detail: null })
  })

  it('takes the sentence of the reason for an attention and the body as its detail', () => {
    const known = has('task.attention.run_failed')
    expect(
      systemCommentView({ kind: 'system', code: 'needs_attention.run_failed', body: 'Exit code 2' }, known),
    ).toEqual({ key: 'task.attention.run_failed', detail: 'Exit code 2' })
    expect(
      systemCommentView({ kind: 'system', code: 'needs_attention.something_new', body: 'x' }, known).key,
    ).toBeNull()
  })
})

describe('the system comments of repeated reports', () => {
  const codes = [
    'reported_again',
    'report_added',
    'report_ignored',
    'closed_as_duplicate',
    'duplicate_not_closed',
    'reopened',
    'retried',
    'moved',
    'work_kept_on_runner',
  ]

  it.each(codes)('shows the detail of %s below its sentence', (code) => {
    const key = `task.systemComment.${code}`
    expect(systemCommentView({ kind: 'system', code, body: '#12: A title' }, has(key))).toEqual({
      key,
      detail: '#12: A title',
    })
  })

  it('names the orchestrator in the language of the person', () => {
    const note = { kind: 'system', code: 'moved', body: 'the orchestrator' }
    expect(systemCommentView(note, () => true, 'Orchestrator').detail).toBe('Orchestrator')
    expect(systemCommentView({ ...note, body: 'octocat' }, () => true, 'Orchestrator').detail).toBe('octocat')
  })
})

it('keeps the automatic evidence separate from the translated heading', () => {
  const key = 'task.systemComment.pre_review_return'
  const body = 'a'.repeat(40) + ' ' + 'b'.repeat(40) + '\n' + 'x'.repeat(400)
  expect(systemCommentView({ kind: 'system', code: 'pre_review_return', body }, has(key))).toEqual({
    key,
    detail: body,
  })
})

it('leaves the verification reason visible as result text', () => {
  const result = { kind: 'result', body: 'The setting already exists.', code: 'verified_empty' }
  expect(systemCommentView(result, () => true)).toEqual({ key: null, detail: null })
})

it.each(['publication_disabled', 'publication_unavailable', 'publication_fallback'])(
  'shows one translated line for %s',
  (code) => {
    const key = `task.systemComment.${code}`
    expect(systemCommentView({ kind: 'system', code, body: 'English' }, has(key))).toEqual({
      key,
      detail: null,
    })
  },
)
