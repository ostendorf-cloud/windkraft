// SPDX-License-Identifier: Elastic-2.0

// The conversation of the mock API: messages, questions, turns and rules. `/__mock/chat` fills it and
// switches the orchestrator to `built-in`.
import type { components } from '@windkraft/api-client'
import { problem } from './mock-problem.ts'
import { longTitle } from './mock-orchestrator.ts'

type Schemas = components['schemas']
type Message = Schemas['OrchestratorMessage']
type Answer = { status: number; body?: unknown }

const mid = (n: number) => `0192f0a0-0000-7000-8000-${String(700 + n).padStart(12, '0')}`
const day = '2026-12-20'
const at = (hour: number) => `${day}T${String(hour).padStart(2, '0')}:00:00Z`

export const pasted = '<img src=x onerror="alert(1)"><b>pasted output</b>'

const task = (n: number, title: string): Schemas['OrchestratorTaskRef'] => ({
  id: `0192f0a0-0000-7000-8000-${String(100 + n).padStart(12, '0')}`,
  number: n,
  project_id: mid(90),
  title,
})

export function createChat(user: Schemas['User']) {
  let messages: Message[] = [] // Oldest first.
  let days: Schemas['OrchestratorDay'][] = []
  let turns: Schemas['OrchestratorTurn'][] = []
  let rules: Schemas['OrchestratorRule'][] = []
  let pageSize = 30
  // The next write that can be refused is refused, with this sentence or the one of the server for it.
  let refusal: { detail: string | null } | null = null
  let next = 100
  let uploads = new Map<string, { file: Schemas['OrchestratorFile']; content: Buffer }>()

  /** The type from the content, as the server takes it. */
  function mediaType(content: Buffer): string | null {
    if (content.subarray(0, 4).toString('latin1') === '\x89PNG') return 'image/png'
    if (content.subarray(0, 5).toString('latin1') === '%PDF-') return 'application/pdf'
    return content.includes(0) ? null : 'text/plain'
  }

  function upload(name: string, content: Buffer): Answer {
    const media = mediaType(content)
    if (!media)
      return {
        status: 400,
        body: {
          type: 'about:blank',
          title: 'validation_failed',
          status: 400,
          code: 'validation_failed',
          errors: [{ field: 'body', code: 'unsupported_file_type' }],
        },
      }
    const file: Schemas['OrchestratorFile'] = {
      id: mid(next++),
      name,
      media_type: media,
      size: content.length,
      created_at: at(11),
      removed_at: null,
      removed_reason: null,
    }
    uploads.set(file.id, { file, content })
    return { status: 201, body: file }
  }

  function content(id: string): Buffer | null {
    return uploads.get(id)?.content ?? null
  }

  function message(extra: Partial<Message>): Message {
    const body = extra.body ?? 'Hello'
    return {
      id: mid(next++),
      author: 'person',
      user,
      turn_id: null,
      length: body.length,
      truncated: false,
      corrects_id: null,
      created_at: at(9),
      actions: [],
      questions: [],
      files: [],
      ...extra,
      body,
    }
  }

  function action(position: number, extra: Partial<Schemas['OrchestratorMessageAction']>) {
    return {
      turn_id: mid(1),
      position,
      operation: 'createTask',
      state: 'done',
      reason: 'No task for it yet.',
      detail: null,
      task: task(1, longTitle),
      entry: null,
      round: null,
      ...extra,
    } satisfies Schemas['OrchestratorMessageAction']
  }

  function reset() {
    messages = []
    days = []
    turns = []
    rules = []
    pageSize = 30
    refusal = null
    next = 100
    uploads = new Map()
  }

  /** `entry` is a performed entry of the log that a person can take back. */
  function fill(entry: Schemas['OrchestratorLogEntry']) {
    reset()
    const asked = message({
      body: `The export is broken.\n${pasted}`,
      actions: [
        action(0, { entry }),
        action(1, {
          operation: 'cancelTask',
          state: 'refused',
          detail: 'The task is already finished.',
          task: task(2, 'Fix login redirect'),
        }),
      ],
    })
    const reply = message({
      author: 'orchestrator',
      user: null,
      created_at: at(10),
      body: `I made a task. ${pasted}\n\n**Two things** are yours.`,
    })
    const effects = (outcome: string) =>
      [task(3, 'Update the changelog'), task(4, longTitle)].map((ref) => ({
        task: ref,
        outcome,
        comment: outcome === 'approve' ? 'Looks right.' : 'Too large.',
        answers:
          outcome === 'approve'
            ? [
                { question_id: 'q1', question_title: 'Ship the export?', selected: ['Yes'] },
                { question_id: 'q2', question_title: '', decide_yourself: true },
              ]
            : [],
        state: null,
      }))
    const question: Schemas['OrchestratorQuestion'] = {
      id: mid(10),
      message_id: reply.id,
      kind: 'question',
      title: 'Which plan goes first?',
      body: 'Both touch the export.',
      options: [
        { label: 'Both now', description: 'They run in parallel.', effects: effects('approve') },
        { label: 'Neither', description: '', effects: effects('reject') },
      ],
      recommended: 0,
      tasks: [task(3, 'Update the changelog'), task(4, longTitle)],
      commands: [],
      expected: '',
      state: 'open',
      answer_option: null,
      answer_id: null,
      answered_by: null,
      closed_reason: null,
      created_at: at(10),
    }
    reply.questions = [
      question,
      {
        ...question,
        id: mid(11),
        kind: 'card',
        title: 'Check the disk',
        body: '',
        options: [],
        recommended: null,
        tasks: [],
        commands: ['df -h /var/lib/windkraft', pasted],
        expected: 'More than 10 GB free.',
      },
    ]
    messages = [asked, reply]
    days = [
      {
        date: day,
        counts: [
          { key: 'plan', operation: 'respondToTask', outcome: 'approve', count: 6 },
          { key: 'answers', operation: 'respondToTask', outcome: 'answer', count: 2 },
        ],
      },
    ]
    const notes = (text: string, open: { id: string; text: string }[]): Schemas['OrchestratorNotes'] => ({
      text,
      open,
      closed: [],
    })
    const turn = (n: number, extra: Partial<Schemas['OrchestratorTurn']>): Schemas['OrchestratorTurn'] => ({
      id: mid(n),
      source: 'built_in',
      stage: 'decide',
      state: 'done',
      run_id: null,
      attempts: 1,
      comment: 'Sorted the message.',
      failure_detail: null,
      brief_bytes: 100,
      notes: null,
      cost_usd: 0.25,
      input_tokens: 10,
      output_tokens: 5,
      created_at: at(9 + n),
      updated_at: at(9 + n),
      ...extra,
    })
    turns = [
      turn(2, {
        notes: notes('The export is fixed first.\nThe release waits.', [
          { id: 'p1', text: 'Watch the export.' },
          { id: 'p2', text: `Ask about ${longTitle}` },
        ]),
      }),
      turn(1, { notes: notes('The export is fixed first.', [{ id: 'p1', text: 'Watch the export.' }]) }),
    ]
  }

  /** Adds old messages and cuts the pages, so that there is something older to load. */
  function older() {
    const old = [1, 2, 3].map((n) =>
      message({ body: `Old message ${n}`, created_at: `2026-12-1${n}T09:00:00Z` }),
    )
    messages = [...old, ...messages]
    pageSize = 2
  }

  /** Adds the turn of a session outside that ended before it saved its notes. */
  function interrupted() {
    const [newest] = turns
    if (newest)
      turns.unshift({
        ...newest,
        id: mid(90),
        source: 'external',
        state: 'dropped',
        notes: null,
        cost_usd: null,
        comment: null,
      })
  }

  /** A wish to discuss a subject, with the round in `state`, and its answer once it ended. */
  function discuss(state: string) {
    reset()
    const round =
      state === 'proposed' || state === 'taken_back' ? null : (state as Schemas['OpinionRoundState'])
    messages = [
      message({
        body: 'Discuss with the others whether we should do X.',
        actions: [
          action(0, {
            operation: 'requestTaskOpinions',
            state: state === 'proposed' || state === 'taken_back' ? state : 'done',
            reason: 'A person asked for it.',
            round: state === 'taken_back' ? 'canceled' : round,
          }),
        ],
      }),
    ]
    if (state !== 'done') return
    messages.push(
      message({
        author: 'orchestrator',
        user: null,
        created_at: at(10),
        body: `They disagree on the default. ${pasted}\n\n[${longTitle}](https://example.com/tasks/1)`,
      }),
    )
  }

  function long() {
    messages.push(message({ body: 'A'.repeat(20) + '…', length: 5000, truncated: true, created_at: at(11) }))
  }

  function refuse(detail: string | null) {
    refusal = { detail }
  }

  function rule(text: string, extra: Partial<Schemas['OrchestratorRule']> = {}): Schemas['OrchestratorRule'] {
    return {
      id: mid(next++),
      text,
      project_id: null,
      project_name: null,
      enabled: true,
      created_at: at(9),
      updated_at: at(9),
      ...extra,
    }
  }

  function addRules() {
    rules = [rule('Ask before you cancel a task.'), rule(longTitle, { enabled: false })]
  }

  function route(
    method: string,
    path: string,
    query: URLSearchParams,
    input: Record<string, unknown>,
    off: boolean,
  ): Answer | null {
    if (path === '/v1/orchestrator/messages' && method === 'GET') {
      const words = (query.get('q') ?? '').toLowerCase().split(/\s+/).filter(Boolean)
      const found = [...messages]
        .reverse()
        .filter((m) => words.every((w) => m.body.toLowerCase().includes(w)))
      const start = Number(query.get('cursor') ?? 0)
      const items = found.slice(start, start + pageSize)
      const more = start + pageSize < found.length
      return {
        status: 200,
        body: {
          items,
          next_cursor: more ? String(start + pageSize) : null,
          days: words.length || start ? [] : days,
        },
      }
    }
    if (path === '/v1/orchestrator/messages' && method === 'POST') {
      if (off) return problem(409, 'conflict', 'The orchestrator is off: nobody reads the conversation.')
      const created = message({
        body: String(input.body),
        corrects_id: (input.corrects_id as string | undefined) ?? null,
        files: ((input.file_ids as string[] | undefined) ?? []).flatMap((id) => uploads.get(id)?.file ?? []),
        created_at: at(12),
      })
      messages.push(created)
      return { status: 201, body: created }
    }
    const file = /^\/v1\/orchestrator\/files\/([^/]+)$/.exec(path)
    if (file && method === 'DELETE') {
      const found = uploads.get(file[1]!)
      if (found) Object.assign(found.file, { removed_at: at(13), removed_reason: 'deleted' })
      return { status: 204 }
    }
    const one = /^\/v1\/orchestrator\/messages\/([^/]+)$/.exec(path)
    if (one && method === 'GET') {
      const found = messages.find((m) => m.id === one[1])
      if (!found) return problem(404, 'not_found')
      return {
        status: 200,
        body: { ...found, body: `${'A'.repeat(20)} and the whole end`, truncated: false },
      }
    }
    const answer = /^\/v1\/orchestrator\/questions\/([^/]+)\/answer$/.exec(path)
    if (answer && method === 'POST') {
      if (off && typeof input.option !== 'number')
        return problem(
          409,
          'conflict',
          'The orchestrator is off: nobody reads this answer. Pick an option that changes a task, or switch the orchestrator on.',
        )
      const question = messages.flatMap((m) => m.questions).find((q) => q.id === answer[1])
      if (!question) return problem(404, 'not_found')
      if (refusal) {
        const { detail } = refusal
        refusal = null
        return problem(409, 'conflict', detail ?? 'The question is not open any more.')
      }
      question.state = 'answered'
      question.answered_by = user.github_login
      if (typeof input.option === 'number') {
        question.answer_option = input.option
        for (const effect of question.options[input.option]?.effects ?? []) effect.state = 'applied'
      }
      return { status: 200, body: question }
    }
    if (path === '/v1/orchestrator/turns' && method === 'GET')
      return { status: 200, body: { items: turns, next_cursor: null, open_times: [] } }
    const retry = /^\/v1\/orchestrator\/turns\/([^/]+)\/retry$/.exec(path)
    if (retry && method === 'POST') return { status: 200, body: { id: retry[1] } }
    if (path === '/v1/orchestrator/rules') {
      if (method === 'GET') return { status: 200, body: { items: rules } }
      // The mock holds two rules at most, so that a test reaches the bound.
      if (rules.length >= 3) return problem(409, 'conflict', 'There are 100 rules already. Delete one first.')
      const created = rule(String(input.text), { project_id: (input.project_id as string | null) ?? null })
      rules.push(created)
      return { status: 201, body: created }
    }
    const single = /^\/v1\/orchestrator\/rules\/([^/]+)$/.exec(path)
    if (single) {
      const found = rules.find((r) => r.id === single[1])
      if (!found) return problem(404, 'not_found')
      if (method === 'DELETE') {
        rules = rules.filter((r) => r !== found)
        return { status: 204 }
      }
      if (input.enabled === true && refusal) {
        const { detail } = refusal
        refusal = null
        return problem(
          409,
          'conflict',
          detail ?? 'The enabled rules would exceed 8192 bytes in the brief. Disable or shorten one first.',
        )
      }
      if (typeof input.text === 'string') found.text = input.text
      if (typeof input.enabled === 'boolean') found.enabled = input.enabled
      return { status: 200, body: found }
    }
    return null
  }

  return { upload, content, reset, fill, older, discuss, long, interrupted, refuse, addRules, route }
}
