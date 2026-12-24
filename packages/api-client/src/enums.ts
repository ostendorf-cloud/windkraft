// SPDX-License-Identifier: Elastic-2.0

import type { components } from './schema'

// The value lists of the contract, one source for the whole app. Each list is
// built from a `Record<Enum, true>`, so a new value in the contract fails the
// type check until it is added here.

type Schemas = components['schemas']

function listOf<T extends string>(record: Record<T, true>): T[] {
  return Object.keys(record) as T[]
}

export const errorCodes = listOf<Schemas['ErrorCode']>({
  unauthenticated: true,
  session_required: true,
  token_limit_reached: true,
  login_not_allowed: true,
  origin_not_allowed: true,
  forbidden: true,
  not_found: true,
  validation_failed: true,
  conflict: true,
  invalid_state: true,
  commits_may_be_lost: true,
  built_in_workflow: true,
  payload_too_large: true,
  rate_limited: true,
  internal: true,
})

export const fieldErrorCodes = listOf<Schemas['FieldErrorCode']>({
  required: true,
  invalid_format: true,
  too_long: true,
  too_short: true,
  out_of_range: true,
  not_unique: true,
  unknown_step: true,
  unknown_provider_account: true,
  name_in_history: true,
  provider_account_mismatch: true,
  invalid_model: true,
  invalid_thinking: true,
  unknown_runner: true,
  unknown_workflow: true,
  unknown_priority_group: true,
  reserved_key: true,
  outcomes_do_not_fit: true,
  not_a_queue_step: true,
  not_in_repository: true,
  in_use: true,
  unknown_project: true,
  archived_project: true,
  invalid_repository_url: true,
  invalid_ref: true,
  unknown_task: true,
  task_canceled: true,
  dependency_cycle: true,
})

export const agentTypes = listOf<Schemas['AgentType']>({
  claude: true,
  codex: true,
  opencode: true,
  antigravity: true,
})

export const providerFamilies = listOf<Schemas['ProviderFamily']>({
  anthropic: true,
  openai: true,
  google: true,
  other: true,
})

export const providerBlocks = listOf<NonNullable<Schemas['ProviderAccount']['blocked_by']>>({
  billing_unknown: true,
  api_without_budget: true,
  limit_pause: true,
  budget_spent: true,
  below_reserve: true,
})

export const providerBillings = listOf<Schemas['ProviderBilling']>({
  subscription: true,
  api: true,
  unknown: true,
})

export const taskStates = listOf<Schemas['TaskState']>({
  backlog: true,
  new: true,
  active: true,
  needs_attention: true,
  done: true,
  canceled: true,
})

export const priorities = listOf<Schemas['Priority']>({
  urgent: true,
  high: true,
  normal: true,
  low: true,
})

export const notificationLevels = listOf<Schemas['NotificationLevel']>({
  normal: true,
  important: true,
  urgent: true,
})

export const askLevels = listOf<Schemas['AskLevel']>({
  everything: true,
  owner_decisions: true,
})

export const stepStatuses = listOf<Schemas['StepStatus']>({
  waiting: true,
  running: true,
  waiting_for_person: true,
  checking: true,
})

export const attentionReasons = listOf<Schemas['AttentionReason']>({
  run_failed: true,
  visit_limit: true,
  step_missing: true,
  stopped: true,
  runner_lost: true,
  check_timeout: true,
  check_error: true,
  agent_blocked: true,
  limit_reached: true,
  dependency_canceled: true,
})

export const commentKinds = listOf<Schemas['CommentKind']>({
  comment: true,
  result: true,
  response: true,
  system: true,
})

export const inboxReasons = listOf<Schemas['InboxReason']>({
  human_step: true,
  needs_attention: true,
  proposal: true,
  secret_caught: true,
})

export const secretSources = listOf<Schemas['SecretSource']>({
  github_login: true,
  runner_token: true,
  variable: true,
  pattern: true,
})

export const caughtSecretResolutions = listOf<Schemas['CaughtSecretResolution']>({
  replaced: true,
  not_a_login: true,
})

export const personReasons = listOf<Schemas['PersonReason']>({
  passed_on: true,
  action: true,
  person_only: true,
  limit: true,
  authority: true,
  no_reaction: true,
  orchestrator_limit: true,
})

export const notificationReasons = listOf<Schemas['NotificationReason']>({
  human_step: true,
  needs_attention: true,
  done: true,
  runner_not_ready: true,
  secret_caught: true,
  proposal: true,
  grouped: true,
  default_branch_red: true,
  orchestrator_not_reacting: true,
})

export const runnerNotReadyCauses = listOf<Schemas['RunnerNotReadyCause']>({
  login: true,
  host_key: true,
  network: true,
  disk: true,
  preflight: true,
})

export const suggestionTargets = listOf<Schemas['SuggestionTarget']>({
  tool: true,
  prompt: true,
  skill: true,
})

export const runStates = listOf<Schemas['RunState']>({
  starting: true,
  running: true,
  succeeded: true,
  failed: true,
  stopped: true,
  lost: true,
})

export const runFailures = listOf<Schemas['RunFailure']>({
  exit_code: true,
  no_result: true,
  invalid_result: true,
  timeout: true,
  usage_limit: true,
  runner_error: true,
})

export const cancelReasons = listOf<Schemas['CancelReason']>({
  duplicate: true,
  not_wanted: true,
})

export const returnReasons = listOf<Schemas['ReturnReason']>({
  finding: true,
  red_check: true,
  conflict: true,
  other: true,
  not_recorded: true,
})

export const failureReasons = listOf<Schemas['FailureReason']>({
  exit_code: true,
  no_result: true,
  invalid_result: true,
  timeout: true,
  usage_limit: true,
  runner_error: true,
  stopped: true,
  lost: true,
  unknown: true,
})

export const humanKinds = listOf<Schemas['HumanKind']>({
  approval: true,
  answers: true,
  action: true,
})

export const checkActions = listOf<Schemas['CheckAction']>({
  wait_for_ci: true,
  merge_pull_request: true,
  wait_for_merge: true,
})

export const sourceKinds = listOf<Schemas['SourceKind']>({
  github: true,
  linear: true,
})

export const incomingStates = listOf<Schemas['IncomingState']>({
  waiting: true,
  started: true,
  ignored: true,
})

export const defaultBranchStates = listOf<Schemas['DefaultBranchState']>({
  red: true,
  pending: true,
  green: true,
  unknown: true,
  no_access: true,
})

export const stepTypes = listOf<Schemas['StepType']>({
  agent: true,
  human: true,
  check: true,
  queue: true,
})

export const orchestratorModes = listOf<Schemas['OrchestratorMode']>({
  off: true,
  'built-in': true,
  external: true,
})

export const orchestratorKeys = listOf<Schemas['OrchestratorKey']>({
  tasks: true,
  triage: true,
  plan: true,
  answers: true,
  pass_on: true,
  hold: true,
  cancel: true,
  runs: true,
  opinions: true,
  step_settings: true,
  limits: true,
  confirm_action: true,
  rules: true,
})

export const orchestratorAuthorityModes = listOf<Schemas['OrchestratorAuthorityMode']>({
  alone: true,
  ask: true,
  never: true,
})

export const orchestratorActionStates = listOf<Schemas['OrchestratorActionState']>({
  pending: true,
  done: true,
  proposed: true,
  refused: true,
  failed: true,
  dropped: true,
  declined: true,
  taken_back: true,
})

export const orchestratorEntryStates = listOf<Schemas['OrchestratorEntryState']>({
  proposed: true,
  done: true,
  declined: true,
  refused: true,
  failed: true,
  taken_back: true,
})

export const takeBackReasons = listOf<NonNullable<Schemas['OrchestratorTakeBack']['reason']>>({
  not_done: true,
  no_way_back: true,
  task_finished: true,
  task_in_backlog: true,
  merged: true,
  step_not_agent: true,
  hold_ended: true,
  round_finished: true,
})

/** The names of the events of `watchEvents`. The contract describes them in text only. */
export const eventNames = [
  'task',
  'comment',
  'session',
  'run',
  'runner',
  'host',
  'scheduler',
  'inbox',
  'workflow',
  'project',
  'initiative',
  'incoming',
  'orchestrator',
  // The server lost events for this client. Read everything again.
  'resync',
] as const

export const initiativeStates = listOf<Schemas['InitiativeState']>({
  asking: true,
  concept_ready: true,
  approved: true,
  building: true,
  waiting_for_owner: true,
  live: true,
  failed: true,
  canceled: true,
})
