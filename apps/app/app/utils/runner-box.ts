// SPDX-License-Identifier: Elastic-2.0
import type { Schemas } from '@windkraft/api-client'

/**
 * What the Runners page says about the box the agents of a runner run in. `earlier` is a runner of
 * an earlier release, which says nothing: it has a version, so it was connected before. Null means
 * there is nothing to say: the box is active, or the runner never connected.
 */
export type RunnerBoxNote = 'off' | 'unavailable' | 'earlier' | null

export function runnerBoxNote(runner: Pick<Schemas['Runner'], 'boundary' | 'version'>): RunnerBoxNote {
  if (runner.boundary) return runner.boundary.state === 'active' ? null : runner.boundary.state
  return runner.version ? 'earlier' : null
}
