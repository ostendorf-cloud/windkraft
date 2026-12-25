// SPDX-License-Identifier: Elastic-2.0

export {}

declare module '#app' {
  interface PageMeta {
    /** The page shows the orchestrator notice itself, so the layout of a phone adds none. */
    ownOrchestratorNotice?: boolean
  }
}
