// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/** What a run started with and used. `null` is unknown, an empty list is none. */
export interface RunContextView {
  briefBytes: number | null
  /** One label per plugin: the id and the version when it has one. */
  plugins: string[] | null
  skills: string[] | null
}

/** The view of a run, or `null` when all three values are unknown. Nothing shows for `null`. */
export function runContextView(
  run: Partial<Pick<Schemas['Run'], 'brief_bytes' | 'plugins' | 'skills'>>,
): RunContextView | null {
  const briefBytes = run.brief_bytes ?? null
  const plugins = run.plugins?.map((p) => (p.version ? `${p.id} ${p.version}` : p.id)) ?? null
  const skills = run.skills ?? null
  if (briefBytes === null && plugins === null && skills === null) return null
  return { briefBytes, plugins, skills }
}

/** How much of a value of a task is known: whether the line says so, with the two numbers. */
export function knownRuns(known: number, ended: number): { known: number; ended: number } | null {
  return known < ended ? { known, ended } : null
}
