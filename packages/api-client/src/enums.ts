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
  program_missing: true,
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
  not_readable: true,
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
  step_cycle: true,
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
  brief_too_large: true,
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
  rental: true,
  human_step: true,
  needs_attention: true,
  done: true,
  runner_not_ready: true,
  secret_caught: true,
  proposal: true,
  grouped: true,
  default_branch_red: true,
  orchestrator_not_reacting: true,
  usage_review: true,
  runner_disconnected: true,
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
  start_others: true,
  triage: true,
  plan: true,
  answers: true,
  pass_on: true,
  hold: true,
  cancel: true,
  runs: true,
  opinions: true,
  step_settings: true,
  projects: true,
  runners: true,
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
  backlog_changed: true,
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
  'incoming',
  'orchestrator',
  'usage_review',
  // The server lost events for this client. Read everything again.
  'resync',
] as const

export const hostOperationStates = listOf<Schemas['HostOperationState']>({
  failed: true,
  running: true,
  succeeded: true,
})

export const hostOperationKinds = listOf<Schemas['HostOperationKind']>({
  check: true,
  logins: true,
  remove: true,
  setup: true,
  update: true,
})

export const hostStepStates = listOf<Schemas['HostStepState']>({
  failed: true,
  pending: true,
  running: true,
  skipped: true,
  succeeded: true,
})

export const statisticsMetrics = listOf<Schemas['StatisticsMetric']>({
  check_failed: true,
  check_repeated: true,
  failed: true,
  finding: true,
  not_first_pass: true,
  repeated: true,
  returned: true,
  rounds: true,
})

export const taskActivityKinds = listOf<Schemas['TaskActivityKind']>({
  checking: true,
  dependency: true,
  limit: true,
  orchestrator: true,
  other: true,
  person: true,
  runner: true,
  running: true,
})

export const runGroupings = listOf<Schemas['RunGroupBy']>({
  account: true,
  runner: true,
  step: true,
})

export const activityFindingKeys = listOf<Schemas['ActivityFindingKey']>({
  dependency: true,
  limit: true,
  little_work: true,
  more_slots: true,
  not_recorded: true,
  nothing_stands_out: true,
  orchestrator: true,
  paused: true,
  person: true,
  runner_missing: true,
  slots_full_host_busy: true,
  slots_full_host_unknown: true,
  too_little_history: true,
})

export const statisticsGroupings = listOf<Schemas['StatisticsGroupBy']>({
  agent_type: true,
  model: true,
  project: true,
  step: true,
})

export const orchestratorTurnStages = listOf<Schemas['OrchestratorTurnStage']>({
  decide: true,
  sort: true,
})

export const orchestratorTurnStates = listOf<Schemas['OrchestratorTurnState']>({
  done: true,
  dropped: true,
  failed: true,
  performing: true,
  running: true,
  waiting: true,
})

export const questionEffectStates = listOf<
  NonNullable<Schemas['OrchestratorQuestion']['options'][number]['effects'][number]['state']>
>({
  applied: true,
  skipped: true,
})

export const orchestratorQuestionStates = listOf<Schemas['OrchestratorQuestionState']>({
  answered: true,
  closed: true,
  open: true,
})

export const strongRunKinds = listOf<Schemas['OpinionStrongRun']['kind']>({
  recommendation: true,
  summary: true,
})

export const opinionLeftOutReasons = listOf<Schemas['OpinionLeftOut']>({
  failed: true,
  limit: true,
  no_account: true,
  no_runner: true,
  repository_not_allowed: true,
  runner_paused: true,
  stopped: true,
})

export const opinionReactionKinds = listOf<Schemas['OpinionReactionKind']>({
  agree: true,
  disagree: true,
  open: true,
})

export const opinionRunStates = listOf<Schemas['OpinionRunState']>({
  canceled: true,
  failed: true,
  left_out: true,
  pending: true,
  running: true,
  succeeded: true,
})

export const opinionStages = listOf<Schemas['OpinionStage']>({
  opinions: true,
  reactions: true,
  recommendation: true,
  summary: true,
})

export const opinionRoundStates = listOf<Schemas['OpinionRoundState']>({
  canceled: true,
  done: true,
  failed: true,
  running: true,
})

export const orchestratorNotReactingCauses = listOf<Schemas['OrchestratorNotReactingCause']>({
  daily_limit: true,
  failed_turns: true,
  no_call: true,
})

export const providerLimitUnavailableReasons = listOf<Schemas['ProviderLimitUnavailable']>({
  api_key: true,
  not_reported: true,
  program_has_no_reading: true,
  read_failed: true,
})

export const releaseTagCheckFailures = listOf<NonNullable<Schemas['ReleaseTagCheckFailure']>>({
  no_permission: true,
  no_tag: true,
  not_installed: true,
  too_large: true,
  unreadable: true,
})

export const releaseTagSkipReasons = listOf<Schemas['ReleaseTagSkipReason']>({
  no_pull_request: true,
  not_merged: true,
  other_repository: true,
  unreadable: true,
})

export const thinkingLevels = listOf<Schemas['ThinkingLevel']>({
  high: true,
  low: true,
  medium: true,
})

export const runnerMetricsRanges = listOf<Schemas['RunnerMetricsRange']>({
  '1h': true,
  '24h': true,
  '30d': true,
  '365d': true,
  '7d': true,
})

export const runnerPlatforms = listOf<Schemas['RunnerPlatform']>({
  kubernetes: true,
  linux: true,
  wsl: true,
})

export const webhookDeliveryStatuses = listOf<Schemas['WebhookDelivery']['status']>({
  delivered: true,
  failed: true,
  pending: true,
})

export const runnerLoginFields = listOf<Schemas['RunnerLoginField']>({
  gh_token: true,
  git_email: true,
  git_name: true,
  signing_key: true,
})

export const hostKeySources = listOf<Schemas['HostKeySource']>({
  generate: true,
  paste: true,
})

export const apiTokenAccessModes = listOf<Schemas['ApiTokenAccess']>({
  create_tasks: true,
  full: true,
  read: true,
})

export const usageSessions = listOf<Schemas['UsageSessions']>({
  all: true,
  external: true,
  runs: true,
})

export const usageReviewProposalKinds = listOf<Schemas['UsageReviewProposalKind']>({
  check: true,
  model: true,
  other: true,
  skill_rule: true,
  skip_step: true,
})

export const usageReviewStates = listOf<Schemas['UsageReviewState']>({
  done: true,
  failed: true,
  running: true,
  waiting: true,
})

export const resultSchemas = listOf<Schemas['ResultSchema']>({
  judgment: true,
  work: true,
})

export const workflowDiffLineKinds = listOf<Schemas['WorkflowDiffLine']['kind']>({
  added: true,
  removed: true,
  same: true,
})

export const signInProgressStates = listOf<Schemas['SignInProgress']>({
  canceled: true,
  expired: true,
  failed: true,
  starting: true,
  succeeded: true,
  waiting: true,
})

export const runnerBoundaryStates = listOf<Schemas['RunnerBoundary']['state']>({
  active: true,
  off: true,
  unavailable: true,
})
