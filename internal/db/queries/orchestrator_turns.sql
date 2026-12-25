-- SPDX-License-Identifier: Elastic-2.0

-- The conversation and the turns of the built-in orchestrator. write_order says
-- which row is newer: the wall clock can step back.

-- Settings of the turns.

-- name: GetOrchestratorTurnSettings :one
SELECT sort_run, decide_run, daily_limit_micros FROM orchestrator WHERE singleton;

-- name: SetOrchestratorSortRun :exec
UPDATE orchestrator SET sort_run = sqlc.narg('choice')::jsonb, updated_at = now() WHERE singleton;

-- name: SetOrchestratorDecideRun :exec
UPDATE orchestrator SET decide_run = sqlc.narg('choice')::jsonb, updated_at = now() WHERE singleton;

-- name: SetOrchestratorDailyLimit :exec
UPDATE orchestrator SET daily_limit_micros = sqlc.narg('micros')::bigint, updated_at = now() WHERE singleton;

-- name: SumTurnCost :one
SELECT COALESCE(sum(r.usage_cost_micros), 0)::bigint
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE s.orchestrator_turn_id IS NOT NULL AND COALESCE(r.ended_at, r.created_at) >= @since::timestamptz;

-- Messages.

-- name: InsertOrchestratorMessage :one
INSERT INTO orchestrator_messages (author, user_id, turn_id, body, corrects_id)
VALUES (@author, sqlc.narg('user_id'), sqlc.narg('turn_id'), @body, sqlc.narg('corrects_id'))
RETURNING id;

-- name: GetOrchestratorMessage :one
SELECT m.id, m.write_order, m.author, m.user_id, COALESCE(m.turn_id, (SELECT e.turn_id FROM orchestrator_events e WHERE e.message_id = m.id AND e.turn_id IS NOT NULL
                     ORDER BY e.write_order DESC LIMIT 1)) AS turn_id,
       m.body, m.corrects_id, m.created_at,
       u.github_login, u.name AS user_name, u.avatar_url
FROM orchestrator_messages m
LEFT JOIN users u ON u.id = m.user_id
WHERE m.id = @id;

-- name: ListOrchestratorMessages :many
-- Newest first. words are lower case LIKE patterns that must all match.
SELECT m.id, m.write_order, m.author, m.user_id, COALESCE(m.turn_id, (SELECT e.turn_id FROM orchestrator_events e WHERE e.message_id = m.id AND e.turn_id IS NOT NULL
                     ORDER BY e.write_order DESC LIMIT 1)) AS turn_id,
       m.body, m.corrects_id, m.created_at,
       u.github_login, u.name AS user_name, u.avatar_url
FROM orchestrator_messages m
LEFT JOIN users u ON u.id = m.user_id
WHERE (NOT @has_cursor::boolean OR m.write_order < @before_order::bigint)
  AND (cardinality(@words::text[]) = 0 OR lower(m.body) LIKE ALL (@words::text[]))
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR m.created_at >= sqlc.narg('from_time')::timestamptz)
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR m.created_at < sqlc.narg('to_time')::timestamptz)
ORDER BY m.write_order DESC
LIMIT @page_size::int;

-- name: ListRecentOrchestratorMessages :many
-- The newest messages that are not part of the input, newest first.
SELECT m.id, m.author, m.body, m.created_at, u.github_login
FROM orchestrator_messages m
LEFT JOIN users u ON u.id = m.user_id
WHERE NOT (m.id = ANY(@skip_ids::uuid[]))
  AND NOT EXISTS (SELECT 1 FROM orchestrator_events e WHERE e.message_id = m.id AND e.state = 'open')
ORDER BY m.write_order DESC
LIMIT @page_size::int;

-- name: NewestMessageOfInput :one
SELECT m.id
FROM orchestrator_events e
JOIN orchestrator_messages m ON m.id = e.message_id
WHERE e.turn_id = @turn_id
ORDER BY m.write_order DESC
LIMIT 1;

-- Events.

-- name: InsertOrchestratorEvent :exec
-- An open event of the same kind and object exists once. A new one wakes a
-- parked one again.
INSERT INTO orchestrator_events (kind, task_id, run_id, message_id, entry_id, project_id, opinion_round_id, release, detail, dedupe, due_at)
VALUES (@kind, sqlc.narg('task_id'), sqlc.narg('run_id'), sqlc.narg('message_id'), sqlc.narg('entry_id'),
        sqlc.narg('project_id'), sqlc.narg('opinion_round_id'), sqlc.narg('release'), sqlc.narg('detail'), @dedupe, @due_at)
ON CONFLICT (dedupe) WHERE state = 'open'
DO UPDATE SET parked = false, detail = EXCLUDED.detail,
    due_at = LEAST(orchestrator_events.due_at, EXCLUDED.due_at), updated_at = now()
WHERE orchestrator_events.parked;

-- name: HasDueEvent :one
SELECT EXISTS (SELECT 1 FROM orchestrator_events WHERE state = 'open' AND NOT parked AND due_at <= @now::timestamptz);

-- name: ListOpenEvents :many
SELECT e.id, e.kind, e.task_id, e.run_id, e.message_id, e.entry_id, e.project_id, e.release, e.detail, e.turn_id, e.opinion_round_id,
       m.body AS message_body, m.corrects_id, u.github_login AS message_login,
       t.number AS task_number, t.title AS task_title
FROM orchestrator_events e
LEFT JOIN orchestrator_messages m ON m.id = e.message_id
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN tasks t ON t.id = e.task_id
WHERE e.state = 'open'
ORDER BY e.write_order
LIMIT @page_size::int;

-- name: ListEventsOfTurn :many
SELECT e.id, e.kind, e.task_id, e.run_id, e.message_id, e.entry_id, e.project_id, e.release, e.detail, e.turn_id, e.opinion_round_id,
       m.body AS message_body, m.corrects_id, u.github_login AS message_login,
       t.number AS task_number, t.title AS task_title
FROM orchestrator_events e
LEFT JOIN orchestrator_messages m ON m.id = e.message_id
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN tasks t ON t.id = e.task_id
WHERE e.turn_id = @turn_id AND e.state = 'taken'
ORDER BY e.write_order;

-- name: EventsWaitSince :one
-- Since when the oldest of the events could have started a turn. A parked event
-- starts none, and one that was parked waits since it woke again.
SELECT COALESCE(min(GREATEST(due_at, updated_at)), @now::timestamptz)::timestamptz
FROM orchestrator_events
WHERE id = ANY(@ids::uuid[]) AND state = 'open' AND NOT parked;

-- name: TakeEvents :exec
UPDATE orchestrator_events SET state = 'taken', turn_id = @turn_id, parked = false, updated_at = now()
WHERE id = ANY(@ids::uuid[]) AND state = 'open';

-- name: FinishTurnEvents :exec
UPDATE orchestrator_events SET state = 'done', updated_at = now() WHERE turn_id = @turn_id AND state = 'taken';

-- name: ReopenTurnEvents :exec
-- The events of a failed turn open again but start nothing. After 3 failed
-- turns one is closed as failed. One that has a newer twin goes.
UPDATE orchestrator_events e
SET failures = e.failures + 1,
    state = CASE
        WHEN e.failures + 1 >= 3 THEN 'failed'
        WHEN EXISTS (SELECT 1 FROM orchestrator_events o WHERE o.dedupe = e.dedupe AND o.state = 'open') THEN 'done'
        ELSE 'open' END,
    parked = true, turn_id = CASE WHEN e.failures + 1 >= 3 THEN e.turn_id END, updated_at = now()
WHERE e.turn_id = @turn_id AND e.state = 'taken';

-- name: UnparkEvents :execrows
UPDATE orchestrator_events SET parked = false, due_at = LEAST(due_at, @now::timestamptz), updated_at = now()
WHERE state = 'open' AND parked;

-- name: DropEvents :exec
UPDATE orchestrator_events SET state = 'dropped', updated_at = now() WHERE state IN ('open', 'taken');

-- name: ListFailedEvents :many
SELECT kind, detail, updated_at FROM orchestrator_events WHERE state = 'failed' ORDER BY write_order DESC LIMIT 20;

-- Turns.

-- name: InsertOrchestratorTurn :one
INSERT INTO orchestrator_turns (stage) VALUES (@stage) RETURNING id;

-- name: GetOpenTurnForUpdate :one
SELECT * FROM orchestrator_turns WHERE state IN ('waiting', 'running', 'performing') FOR UPDATE;

-- name: GetOpenTurn :one
SELECT * FROM orchestrator_turns WHERE state IN ('waiting', 'running', 'performing');

-- name: GetOrchestratorTurnForUpdate :one
SELECT * FROM orchestrator_turns WHERE id = @id FOR UPDATE;

-- name: GetOrchestratorTurn :one
SELECT * FROM orchestrator_turns WHERE id = @id;

-- name: GetTurnOfRunForUpdate :one
SELECT * FROM orchestrator_turns WHERE run_id = @run_id FOR UPDATE;

-- name: StartOrchestratorTurn :exec
UPDATE orchestrator_turns
SET state = 'running', stage = @stage, run_id = @run_id, attempts = attempts + 1, brief_bytes = @brief_bytes, updated_at = now()
WHERE id = @id;

-- name: RequeueOrchestratorTurn :exec
UPDATE orchestrator_turns
SET state = 'waiting', stage = @stage, failure_detail = @failure_detail,
    attempts = GREATEST(attempts - @refund::int, 0), interruptions = @interruptions, updated_at = now()
WHERE id = @id;

-- name: SetOrchestratorTurnResult :exec
UPDATE orchestrator_turns
SET state = @state, comment = sqlc.narg('comment'), notes = sqlc.narg('notes')::jsonb, failure_detail = NULL, updated_at = now()
WHERE id = @id;

-- name: FinishOrchestratorTurn :exec
UPDATE orchestrator_turns
SET state = @state, failure_detail = COALESCE(sqlc.narg('failure_detail'), failure_detail), updated_at = now()
WHERE id = @id AND state IN ('waiting', 'running', 'performing', 'failed');

-- name: ListOrchestratorTurns :many
-- Newest first, each with the usage of all its runs.
SELECT t.id, t.write_order, t.source, t.stage, t.state, t.run_id, t.attempts, t.comment, t.failure_detail, t.brief_bytes, t.notes,
       t.created_at, t.updated_at,
       u.cost_micros, u.input_tokens, u.output_tokens
FROM orchestrator_turns t
LEFT JOIN LATERAL (
    SELECT COALESCE(sum(r.usage_cost_micros), 0)::bigint AS cost_micros, COALESCE(sum(r.usage_input_tokens), 0)::bigint AS input_tokens,
           COALESCE(sum(r.usage_output_tokens), 0)::bigint AS output_tokens
    FROM runs r JOIN sessions s ON s.id = r.session_id
    WHERE s.orchestrator_turn_id = t.id
) u ON true
WHERE (NOT @has_cursor::boolean OR t.write_order < @before_order::bigint)
ORDER BY t.write_order DESC
LIMIT @page_size::int;

-- name: GetNotesBefore :one
-- The newest notes of a turn that wrote some.
SELECT notes FROM orchestrator_turns WHERE notes IS NOT NULL ORDER BY write_order DESC LIMIT 1;

-- name: GetLastFailedTurn :one
-- The newest turn that ended, when it failed.
SELECT id, state, failure_detail, updated_at FROM orchestrator_turns
WHERE state IN ('done', 'failed')
ORDER BY write_order DESC
LIMIT 1;

-- name: InsertOrchestratorTurnSession :one
INSERT INTO sessions (orchestrator_turn_id, step_key, step_name, runner_id, account, login, agent_type, model, thinking)
VALUES (@turn_id, @step_key, @step_name, @runner_id, @account, @login, @agent_type, @model, @thinking)
RETURNING id;

-- name: GetAliveTurnSession :one
SELECT id, runner_id, account, login, agent_type, model, thinking
FROM sessions
WHERE orchestrator_turn_id = @turn_id AND step_key = @step_key AND NOT ended;

-- Actions.

-- name: InsertTurnAction :one
INSERT INTO orchestrator_turn_actions (turn_id, position, message_id, action, state, detail)
VALUES (@turn_id, @position, sqlc.narg('message_id'), @action, @state, sqlc.narg('detail'))
RETURNING id;

-- name: ListActionsOfTurn :many
SELECT id, turn_id, position, message_id, action, state, detail, entry_id, task_id
FROM orchestrator_turn_actions WHERE turn_id = @turn_id ORDER BY position;

-- name: LockPendingAction :one
SELECT id FROM orchestrator_turn_actions WHERE id = @id AND state = 'pending' FOR UPDATE;

-- name: SetTurnActionState :exec
UPDATE orchestrator_turn_actions
SET state = @state, detail = sqlc.narg('detail'), entry_id = sqlc.narg('entry_id'), task_id = sqlc.narg('task_id'), updated_at = now()
WHERE id = @id AND state = 'pending';

-- name: GetTurnAction :one
SELECT state, task_id FROM orchestrator_turn_actions WHERE id = @id;

-- name: DropPendingActions :exec
UPDATE orchestrator_turn_actions SET state = 'dropped', detail = @detail::text, updated_at = now() WHERE state = 'pending';

-- name: ListActionsOfMessages :many
-- The actions under messages, with what the log says since.
-- A task that came with accepting a proposal is named by the log only.
SELECT a.id, a.turn_id, a.position, a.message_id, a.action, a.state, a.detail, a.entry_id, t.id AS task_id,
       l.state AS entry_state, t.number AS task_number, t.title AS task_title, t.project_id AS task_project_id,
       o.state AS round_state
FROM orchestrator_turn_actions a
LEFT JOIN orchestrator_log l ON l.id = a.entry_id
LEFT JOIN opinion_rounds o ON l.operation = 'requestTaskOpinions' AND o.id = (l.result ->> 'round_id')::uuid
LEFT JOIN tasks t ON t.id = COALESCE(a.task_id, l.task_id)
WHERE a.message_id = ANY(@message_ids::uuid[])
ORDER BY a.turn_id, a.position;

-- name: ListRefusedActions :many
-- What was refused or failed since the last turn that decided, also the
-- actions that the log holds no entry of.
SELECT a.position, a.action, a.state, a.detail, l.state AS entry_state, l.detail AS entry_detail, t.number AS task_number,
       p.name AS project_name, r.name AS runner_name
FROM orchestrator_turn_actions a
JOIN orchestrator_turns u ON u.id = a.turn_id
LEFT JOIN orchestrator_log l ON l.id = a.entry_id
-- A failed action keeps no task of its own: the one it was about is in it.
LEFT JOIN tasks t ON t.id = COALESCE(a.task_id, (a.action->>'task_id')::uuid)
LEFT JOIN projects p ON p.id = (a.action->>'project_id')::uuid
LEFT JOIN runners r ON r.id = (a.action->>'runner_id')::uuid
WHERE u.write_order >= COALESCE(
          (SELECT max(d.write_order) FROM orchestrator_turns d
           WHERE d.stage = 'decide' AND d.state = 'done' AND d.id <> @turn_id), 0)
  AND (a.state IN ('refused', 'failed', 'dropped') OR l.state IN ('failed', 'declined'))
ORDER BY u.write_order, a.position
LIMIT 100;

-- Questions and cards.

-- name: InsertQuestion :one
INSERT INTO orchestrator_questions (message_id, kind, title, body, options, recommended, task_ids, commands, expected)
VALUES (@message_id, @kind, @title, @body, @options, sqlc.narg('recommended'), @task_ids, @commands, @expected)
RETURNING id;

-- name: InsertQuestionEffect :exec
INSERT INTO orchestrator_question_effects (question_id, option_index, task_id, request_id, response)
VALUES (@question_id, @option_index, @task_id, @request_id, @response);

-- name: CountOpenQuestions :one
SELECT count(*) FROM orchestrator_questions WHERE state = 'open';

-- name: ListOpenQuestions :many
SELECT * FROM orchestrator_questions WHERE state = 'open' ORDER BY write_order LIMIT 100;

-- name: GetQuestionForUpdate :one
SELECT * FROM orchestrator_questions WHERE id = @id FOR UPDATE;

-- name: ListQuestionsOfMessages :many
SELECT q.*, u.github_login AS answered_login
FROM orchestrator_questions q
LEFT JOIN users u ON u.id = q.answered_by
WHERE q.message_id = ANY(@message_ids::uuid[])
ORDER BY q.write_order;

-- name: ListEffectsOfQuestions :many
SELECT e.question_id, e.option_index, e.task_id, e.request_id, e.response, e.state,
       t.number AS task_number, t.title AS task_title, t.project_id AS task_project_id
FROM orchestrator_question_effects e
JOIN tasks t ON t.id = e.task_id
WHERE e.question_id = ANY(@question_ids::uuid[])
ORDER BY e.question_id, e.option_index, t.number;

-- name: SetQuestionAnswered :exec
UPDATE orchestrator_questions
SET state = 'answered', answer_option = sqlc.narg('answer_option'), answer_id = sqlc.narg('answer_id'),
    answered_by = @answered_by, updated_at = now()
WHERE id = @id;

-- name: CloseQuestion :execrows
UPDATE orchestrator_questions SET state = 'closed', closed_reason = @reason, updated_at = now()
WHERE id = @id AND state = 'open';

-- name: SetEffectState :exec
UPDATE orchestrator_question_effects SET state = @state, updated_at = now()
WHERE question_id = @question_id AND option_index = @option_index AND task_id = @task_id;

-- name: ListQuestionTaskRefs :many
SELECT id, number, project_id, title FROM tasks WHERE id = ANY(@ids::uuid[]) ORDER BY number;

-- Times.

-- name: InsertTime :one
INSERT INTO orchestrator_times (at, note, turn_id) VALUES (@at, @note, @turn_id) RETURNING id;

-- name: CountOpenTimes :one
SELECT count(*) FROM orchestrator_times WHERE state = 'open';

-- name: ListOpenTimes :many
SELECT id, at, note FROM orchestrator_times WHERE state = 'open' ORDER BY at, id LIMIT 20;

-- name: DropTime :execrows
UPDATE orchestrator_times SET state = 'dropped', updated_at = now() WHERE id = @id AND state = 'open';

-- name: FireDueTimes :many
UPDATE orchestrator_times SET state = 'fired', updated_at = now()
WHERE state = 'open' AND at <= @now::timestamptz
RETURNING id, note;

-- name: DropTimes :exec
UPDATE orchestrator_times SET state = 'dropped', updated_at = now() WHERE state = 'open';

-- Rules.

-- name: ListOrchestratorRules :many
SELECT r.id, r.text, r.project_id, r.enabled, r.created_at, r.updated_at, p.name AS project_name
FROM orchestrator_rules r
LEFT JOIN projects p ON p.id = r.project_id
ORDER BY r.created_at, r.id
LIMIT 200;

-- name: GetOrchestratorRule :one
SELECT r.id, r.text, r.project_id, r.enabled, r.created_at, r.updated_at, p.name AS project_name
FROM orchestrator_rules r
LEFT JOIN projects p ON p.id = r.project_id
WHERE r.id = @id;

-- name: LockOrchestratorRules :exec
SELECT pg_advisory_xact_lock(hashtext('orchestrator_rules'));

-- name: InsertOrchestratorRule :one
INSERT INTO orchestrator_rules (text, project_id, enabled) VALUES (@text, sqlc.narg('project_id'), @enabled) RETURNING id;

-- name: UpdateOrchestratorRule :exec
UPDATE orchestrator_rules SET text = @text, project_id = sqlc.narg('project_id'), enabled = @enabled, updated_at = now()
WHERE id = @id;

-- name: DeleteOrchestratorRule :execrows
DELETE FROM orchestrator_rules WHERE id = @id;

-- What the orchestrator is woken for by a check.

-- name: ListRunningTaskRuns :many
-- The running runs of tasks that run for at least 15 minutes and have no event
-- yet.
SELECT r.id AS run_id, r.workflow_id, r.started_at::timestamptz AS started_at, t.id AS task_id, t.number AS task_number,
       s.step_key, s.step_name
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN tasks t ON t.id = s.task_id
WHERE r.state = 'running' AND r.started_at < @started_before::timestamptz
  AND NOT EXISTS (SELECT 1 FROM orchestrator_events e WHERE e.run_id = r.id AND e.kind = 'run_slow')
ORDER BY r.id
LIMIT 200;

-- name: ListStepDurations :many
-- How long the last 50 ended runs of a workflow step took, in seconds.
SELECT EXTRACT(epoch FROM r.ended_at - r.started_at)::float8 AS seconds
FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.workflow_id = sqlc.narg('workflow_id')::uuid AND s.step_key = @step_key
  AND r.ended_at IS NOT NULL AND r.started_at IS NOT NULL
ORDER BY r.ended_at DESC
LIMIT 50;

-- name: ListPlannedReleases :many
-- The unpublished releases that tasks are planned for.
SELECT t.project_id, t.target_release::text AS release, p.name AS project_name,
       count(*) FILTER (WHERE t.state = 'done') AS done,
       count(*) FILTER (WHERE t.state <> 'done') AS open,
       COALESCE(string_agg(t.id::text, ',' ORDER BY t.id) FILTER (WHERE t.state <> 'done'), '')::text AS open_tasks,
       COALESCE(max(t.state_changed_at) FILTER (WHERE t.state = 'done'), 'epoch')::timestamptz AS last_done_at
FROM tasks t
JOIN projects p ON p.id = t.project_id AND NOT p.archived
WHERE t.target_release IS NOT NULL AND t.state <> 'canceled'
  AND NOT EXISTS (SELECT 1 FROM project_releases x WHERE x.project_id = t.project_id AND x.version = t.target_release)
GROUP BY t.project_id, t.target_release, p.name
ORDER BY t.project_id, t.target_release;

-- name: GetReleaseMark :one
SELECT open_tasks, noted FROM orchestrator_release_marks WHERE project_id = @project_id AND release = @release;

-- name: SetReleaseMark :exec
INSERT INTO orchestrator_release_marks (project_id, release, open_tasks, noted)
VALUES (@project_id, @release, @open_tasks, @noted)
ON CONFLICT (project_id, release) DO UPDATE SET open_tasks = EXCLUDED.open_tasks, noted = EXCLUDED.noted, updated_at = now();

-- name: NeedsFallback :one
-- An item that is not held was with the orchestrator for over 30 minutes
-- without an entry of the log, and no check of the last 2 hours said so.
SELECT EXISTS (
    SELECT 1 FROM tasks t
    LEFT JOIN task_stays s ON s.task_id = t.id AND s.ended_at IS NULL
    WHERE t.attention_audience = 'orchestrator'
      AND (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person'))
      AND NOT EXISTS (SELECT 1 FROM task_holds h WHERE h.task_id = t.id AND h.ended_at IS NULL)
      AND COALESCE(s.started_at, t.attention_at, t.step_entered_at, t.updated_at) < @waiting_before::timestamptz
      AND NOT EXISTS (SELECT 1 FROM orchestrator_log l
                      WHERE l.task_id = t.id
                        AND l.created_at >= COALESCE(s.started_at, t.attention_at, t.step_entered_at, t.updated_at))
) AND NOT EXISTS (
    SELECT 1 FROM orchestrator_events WHERE kind = 'fallback' AND due_at > @checked_after::timestamptz
);

-- name: ListStateTasks :many
-- One line per open task for the brief, the waiting ones first.
SELECT t.id, t.number, t.title, t.project_id, t.state, t.step_key, t.step_status, t.attention_audience,
       t.attention_reason, t.attention_level, t.target_release
FROM tasks t
JOIN projects p ON p.id = t.project_id AND NOT p.archived
WHERE t.state NOT IN ('done', 'canceled')
ORDER BY (t.state = 'needs_attention' OR (t.state = 'active' AND t.step_status = 'waiting_for_person')) IS TRUE DESC,
         (t.state = 'backlog'), t.priority_rank, t.number DESC
LIMIT @page_size::int;

-- name: CountOpenStateTasks :one
SELECT count(*) FROM tasks t
JOIN projects p ON p.id = t.project_id AND NOT p.archived
WHERE t.state NOT IN ('done', 'canceled');

-- The open holds, waiting items first, then tasks in the backlog.
-- name: ListBriefHolds :many
SELECT t.number, h.reason, h.by_orchestrator, (t.state = 'backlog')::boolean AS in_backlog
FROM task_holds h
JOIN tasks t ON t.id = h.task_id
WHERE h.ended_at IS NULL
ORDER BY (t.state = 'backlog'), t.number
LIMIT 100;

-- Whether a task came from outside text: from an incoming item, or its direct
-- parent did.
-- name: TaskFromSource :one
SELECT (t.created_by = 'source'
        OR EXISTS (SELECT 1 FROM incoming_items i WHERE i.task_id = t.id OR i.task_id = t.parent_task_id))::boolean
FROM tasks t
WHERE t.id = @id;

-- A page of the tasks in the backlog that the orchestrator may start, after the
-- task the cursor names, in the order of the scheduler. own takes the tasks it
-- put there itself, others the ones somebody else did, without the tasks from
-- sources (see TaskFromSource). A held task, one with an open dependency and one
-- with a proposed start are left out.
-- name: ListStartableBacklog :many
WITH b AS (
    SELECT t.id, t.number, t.title, t.project_id, p.repository_url, t.created_at,
           NOT EXISTS (SELECT 1 FROM sessions s WHERE s.task_id = t.id) AS not_ran,
           (CASE WHEN t.priority_rank = 0 THEN -1 ELSE g.group_number + t.priority_rank - 2 END)::int AS place
    FROM tasks t
    JOIN projects p ON p.id = t.project_id AND NOT p.archived
    JOIN project_group_numbers g ON g.project_id = t.project_id
    WHERE t.state = 'backlog'
      AND ((t.backlog_by_orchestrator AND @own::boolean)
           OR (NOT t.backlog_by_orchestrator AND @others::boolean AND t.created_by <> 'source'
               AND NOT EXISTS (SELECT 1 FROM incoming_items i WHERE i.task_id = t.id OR i.task_id = t.parent_task_id)))
      AND NOT EXISTS (SELECT 1 FROM task_holds h WHERE h.task_id = t.id AND h.ended_at IS NULL)
      AND NOT EXISTS (SELECT 1 FROM task_dependencies d JOIN tasks u ON u.id = d.blocked_by_id
                      WHERE d.task_id = t.id AND d.waived_at IS NULL AND u.state <> 'done')
      AND NOT EXISTS (SELECT 1 FROM orchestrator_log l
                      WHERE l.task_id = t.id AND l.state = 'proposed' AND l.operation = 'activateTask')
)
SELECT id, number, title, project_id, repository_url, place, not_ran, created_at
FROM b
WHERE (place, not_ran, created_at, id) > (@after_place::int, @after_not_ran::boolean, @after_created::timestamptz, @after_id::uuid)
ORDER BY place, not_ran, created_at, id
LIMIT @page_size::int;

-- Whether free slots woke the orchestrator a short while ago, or still wait to.
-- name: FreeSlotsWoken :one
SELECT EXISTS (SELECT 1 FROM orchestrator_events
               WHERE kind = 'free_slots' AND (state = 'open' OR due_at > @since::timestamptz));

-- name: ListBriefProposals :many
SELECT l.operation, l.reason, t.number AS task_number, p.name AS project_name, r.name AS runner_name
FROM orchestrator_log l
LEFT JOIN tasks t ON t.id = l.task_id
LEFT JOIN projects p ON p.id = l.project_id
LEFT JOIN runners r ON r.id = l.runner_id
WHERE l.state = 'proposed'
ORDER BY l.id
LIMIT 100;

-- name: CountActionFailure :one
UPDATE orchestrator_turn_actions SET failures = failures + 1, updated_at = now()
WHERE id = @id AND state = 'pending'
RETURNING failures;

-- name: GetRoundReason :one
-- The reason of the entry of the log that started a round.
SELECT reason FROM orchestrator_log
WHERE operation = 'requestTaskOpinions' AND result ->> 'round_id' = @round_id::text
LIMIT 1;

-- name: ListQuestionTitlesOfRequests :many
SELECT request_id, question_id, title FROM human_request_questions WHERE request_id = ANY(@request_ids::uuid[]);

-- The turns of a session outside (decisions/0009).

-- name: GetOrchestratorWait :one
SELECT mode, wait_id, wait_seen_at FROM orchestrator WHERE singleton;

-- A new wait is the newest one from now on.
-- name: SetOrchestratorWait :exec
UPDATE orchestrator SET wait_id = @wait_id, wait_seen_at = @seen_at::timestamptz, updated_at = now() WHERE singleton;

-- name: ClearOrchestratorWait :exec
UPDATE orchestrator SET wait_id = NULL, wait_seen_at = NULL, updated_at = now() WHERE singleton;

-- name: TouchOrchestratorWait :execrows
UPDATE orchestrator SET wait_seen_at = @seen_at::timestamptz
WHERE singleton AND wait_id = @wait_id
  AND (wait_seen_at IS NULL OR wait_seen_at <= @noted_before::timestamptz);

-- name: InsertExternalTurn :one
INSERT INTO orchestrator_turns (source, stage, state, wait_id, interrupted_from)
VALUES ('external', 'decide', 'running', @wait_id, sqlc.narg('interrupted_from'))
RETURNING id;

-- name: SetExternalTurnBriefBytes :exec
UPDATE orchestrator_turns SET brief_bytes = @brief_bytes, attempts = 1 WHERE id = @id;

-- name: GetNewestExternalTurn :one
SELECT * FROM orchestrator_turns WHERE source = 'external' ORDER BY write_order DESC LIMIT 1;

-- A run of a turn of the built-in orchestrator that has not ended yet.
-- name: HasLiveTurnRun :one
SELECT EXISTS (
    SELECT 1 FROM runs r JOIN sessions s ON s.id = r.session_id
    WHERE s.orchestrator_turn_id IS NOT NULL AND r.state IN ('starting', 'running')
);

-- name: WakeTwinsOfTurn :exec
-- An open event that says what one of the turn says is due at once.
UPDATE orchestrator_events o SET due_at = @now::timestamptz, parked = false, updated_at = now()
FROM orchestrator_events e
WHERE e.turn_id = @turn_id AND e.state = 'taken' AND o.dedupe = e.dedupe AND o.state = 'open';

-- name: ReturnTurnEvents :exec
-- The events of a turn that a newer wait took over are due again. They keep the
-- turn, which delivered them last. One that has a newer twin goes.
UPDATE orchestrator_events e
SET state = CASE WHEN EXISTS (SELECT 1 FROM orchestrator_events o WHERE o.dedupe = e.dedupe AND o.state = 'open')
                 THEN 'done' ELSE 'open' END,
    due_at = @now::timestamptz, updated_at = now()
WHERE e.turn_id = @turn_id AND e.state = 'taken';

-- name: CountOpenEvents :one
SELECT count(*) FROM orchestrator_events WHERE state = 'open';

-- What the session did since a turn: the entries of the log and its messages.
-- name: ListSessionEntriesSince :many
SELECT l.operation, l.state, l.reason, t.number AS task_number
FROM orchestrator_log l
LEFT JOIN tasks t ON t.id = l.task_id
WHERE l.source = 'external' AND l.created_at >= @since::timestamptz
ORDER BY l.created_at, l.id
LIMIT 100;

-- name: ListSessionMessagesSince :many
SELECT id, body FROM orchestrator_messages
WHERE author = 'orchestrator' AND write_order > @after_order::bigint
ORDER BY write_order
LIMIT 20;

-- name: GetMessageOfTurn :one
SELECT id FROM orchestrator_messages WHERE turn_id = @turn_id AND author = 'orchestrator' LIMIT 1;

-- The turn from outside that delivered a message of a person last.
-- name: GetDeliveryOfMessage :one
SELECT u.id
FROM orchestrator_events e
JOIN orchestrator_turns u ON u.id = e.turn_id
WHERE e.message_id = @message_id AND u.source = 'external'
ORDER BY u.write_order DESC
LIMIT 1;

-- name: AddDeliveryAction :exec
-- The same open proposal sent again adds no second row.
INSERT INTO orchestrator_turn_actions (turn_id, position, message_id, action, state, detail, entry_id, task_id)
SELECT @turn_id::uuid, COALESCE((SELECT max(position) + 1 FROM orchestrator_turn_actions WHERE turn_id = @turn_id::uuid), 0),
       @message_id::uuid, @action::jsonb, @state::text, sqlc.narg('detail')::text, @entry_id::uuid, sqlc.narg('task_id')::uuid
WHERE NOT EXISTS (SELECT 1 FROM orchestrator_turn_actions WHERE entry_id = @entry_id::uuid);
