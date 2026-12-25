// SPDX-License-Identifier: Elastic-2.0

// The rules of a person as text: what a person pastes to add several at once, and what the export
// writes. One rule per line, `## <repository address>` for the rules of a project. The format exists here
// only.

import type { Schemas } from '@windkraft/api-client'

/** The bounds of the server. */
export const maxRules = 100
export const maxRuleChars = 500
export const maxRulesBytes = 16000

type Project = Pick<Schemas['Project'], 'id' | 'name' | 'repository_url' | 'archived'>
type Rule = Pick<Schemas['OrchestratorRule'], 'text' | 'project_id' | 'project_name' | 'enabled'>

export type LineState = 'exists' | 'tooLong' | 'unknownProject' | 'ambiguousProject' | 'notHeading'

/** One line the preview shows: a rule, or a heading that is wrong. */
export interface ParsedLine {
  /** The number of the line in the text, from 1. */
  line: number
  kind: 'rule' | 'heading'
  text: string
  /** `null` is all projects. `undefined` is no project: the heading above is wrong. */
  projectId: string | null | undefined
  projectName: string | null
  chars: number
  state: LineState | null
}

/** Why the rules cannot be saved. `line` is the first wrong one. */
export type Refusal =
  | { reason: 'line'; line: number; state: Exclude<LineState, 'exists'> }
  | { reason: 'tooMany' | 'tooBig' | 'nothingNew' }

export interface ParsedRules {
  lines: ParsedLine[]
  /** The rules the save sends, and the line of each. */
  added: { line: number; text: string; project_id: string | null }[]
  /** The bytes of all enabled rules after the save. */
  bytes: number
  refusal: Refusal | null
}

/** White space runs as one space, as the brief writes a rule. */
function oneLine(text: string): string {
  return text.trim().replace(/\s+/g, ' ')
}

/**
 * The size of the line of a rule in the brief: its bytes and the scope in front of it. A preview: the
 * brief also splits runs of three or more `<` or `>`. The server decides.
 */
export function ruleBytes(text: string, projectId: string | null): number {
  return new TextEncoder().encode(oneLine(text)).length + (projectId === null ? 18 : 50)
}

/** `owner/name` in lower case of an address in the SSH or the HTTPS form, else `null`. */
function repositoryKey(url: string): string | null {
  const match = /^(?:git@github\.com:|https:\/\/github\.com\/)([^/\s]+\/[^/\s]+?)(?:\.git)?\/?$/i.exec(url)
  return match?.[1]?.toLowerCase() ?? null
}

/** The project of a repository. An archived one counts only when no other matches. */
function findProject(key: string, projects: readonly Project[]): Project | LineState {
  const all = projects.filter((project) => repositoryKey(project.repository_url) === key)
  const active = all.filter((project) => !project.archived)
  const found = active.length > 0 ? active : all
  if (found.length > 1) return 'ambiguousProject'
  return found[0] ?? 'unknownProject'
}

const ruleKey = (text: string, projectId: string | null) => `${projectId ?? ''}\n${oneLine(text)}`

export function parseRules(
  text: string,
  projects: readonly Project[],
  existing: readonly Rule[],
): ParsedRules {
  const lines: ParsedLine[] = []
  const added: ParsedRules['added'] = []
  const known = new Set(existing.map((rule) => ruleKey(rule.text, rule.project_id)))
  let projectId: string | null | undefined = null
  let projectName: string | null = null
  let bytes = existing.reduce((sum, r) => sum + (r.enabled ? ruleBytes(r.text, r.project_id) : 0), 0)

  text.split('\n').forEach((raw, index) => {
    const line = index + 1
    const trimmed = raw.trim()
    if (trimmed === '') return
    // The end of the line counts like a space: trimming turns `## ` into `##`.
    if (/^#{1,6}(?:\s|$)/.test(trimmed)) {
      const key = /^##(?:\s|$)/.test(trimmed) ? repositoryKey(trimmed.slice(2).trim()) : null
      const found = key === null ? 'notHeading' : findProject(key, projects)
      if (typeof found === 'string') {
        projectId = undefined
        projectName = null
        const chars = [...trimmed].length
        lines.push({ line, kind: 'heading', text: trimmed, projectId, projectName, chars, state: found })
      } else {
        projectId = found.id
        projectName = found.name
      }
      return
    }
    const rule = oneLine(trimmed.replace(/^[-*](?:\s+|$)/, ''))
    if (rule === '') return
    const chars = [...rule].length
    let state: LineState | null = null
    if (chars > maxRuleChars) state = 'tooLong'
    else if (projectId !== undefined && known.has(ruleKey(rule, projectId))) state = 'exists'
    lines.push({ line, kind: 'rule', text: rule, projectId, projectName, chars, state })
    if (state === null && projectId !== undefined) {
      known.add(ruleKey(rule, projectId))
      added.push({ line, text: rule, project_id: projectId })
      bytes += ruleBytes(rule, projectId)
    }
  })

  return {
    lines,
    added,
    bytes,
    refusal: refusalOf(lines, existing.length + added.length, added.length, bytes),
  }
}

function refusalOf(lines: ParsedLine[], total: number, added: number, bytes: number): Refusal | null {
  for (const { line, state } of lines) {
    if (state !== null && state !== 'exists') return { reason: 'line', line, state }
  }
  if (added === 0) return { reason: 'nothingNew' }
  if (total > maxRules) return { reason: 'tooMany' }
  if (bytes > maxRulesBytes) return { reason: 'tooBig' }
  return null
}

/**
 * The enabled rules as text. Every rule gets `- ` in front, so that its own text is never read as a
 * list marker or a heading. Rules for all projects come first, then one block per repository.
 */
export function formatRules(rules: readonly Rule[], projects: readonly Project[]): string {
  const general: string[] = []
  const blocks = new Map<string, { heading: string; rules: string[] }>()
  for (const rule of rules) {
    if (!rule.enabled) continue
    const line = `- ${oneLine(rule.text)}`
    if (rule.project_id === null) {
      general.push(line)
      continue
    }
    // A project that is not in the list keeps a heading that no import accepts, never none.
    const url =
      projects.find((project) => project.id === rule.project_id)?.repository_url ??
      rule.project_name ??
      rule.project_id
    const key = repositoryKey(url) ?? url
    const block = blocks.get(key) ?? { heading: `## ${url}`, rules: [] }
    block.rules.push(line)
    blocks.set(key, block)
  }
  const parts = [general, ...[...blocks.values()].map((block) => [block.heading, ...block.rules])]
  const out = parts
    .filter((part) => part.length > 0)
    .map((part) => part.join('\n'))
    .join('\n\n')
  return out === '' ? '' : `${out}\n`
}
