// SPDX-License-Identifier: Elastic-2.0
import type { Schemas } from '@windkraft/api-client'

/**
 * The answer of a write of a person. The server answers only the orchestrator with a proposal
 * (202), so the type of the answer leaves the proposal out.
 */
export type Performed<T> = Exclude<T, Schemas['OrchestratorLogEntry']>
