# Tasks

The rules of a task are in "Life of a task" and "Steps" in `api/openapi.yaml`. This page says how the server applies them.

## One transition function

Every change of a task goes through one function, `engine.Decide`. It reads a snapshot of the task and the steps of its workflow and returns the new snapshot with a list of effects. It has no side effects. A thin layer around it locks the task row, loads the snapshot, saves the result and writes the effects in one transaction. Events, frames to a runner and web push go out after the commit.

The handlers, the results of runs and checks, the answers of people, the scheduler and the change of a workflow all use it. So the rules live in one place.

## Valid actions

| State | Valid actions |
|---|---|
| `new` | defer, cancel |
| `backlog` | activate, cancel |
| `active` | defer, cancel, and respond while `step_status` is `waiting_for_person` |
| `needs_attention` | retry, move, rebind, defer, cancel |
| `done`, `canceled` | none |

An action in another state answers `invalid_state`.

## Entering a step

- A task of a person skips a step with `skip_for_user_tasks`. The skipped step counts no visit and creates no request.
- Every entry counts a visit. One more than `max_visits` moves the task to `needs_attention` with the reason `visit_limit`. `step_key` then names the step it could not enter.
- An agent step sets `step_status` to `waiting`. The scheduler starts the run.
- A human step creates the pending request with a new ID and the outcomes of its kind, and puts the task in the inbox. The `answers` kind carries the questions of the last agent step. With `skip_without_questions` and no questions the step ends at once with `answered`.
- A check step creates the pending check for the runner of the task. Without a pull request or without a runner the task moves to `needs_attention` with the reason `check_error`.
- A queue step waits when the step after it is an agent step. Otherwise the task leaves at once.
- `next` on the last step, and `done`, end the task as `done`. `canceled` ends it as `canceled`, like the action `cancel`.

## Leaving a step

Leaving a step stops its run, cancels its pending check and closes its open request. Ending a task as `done` or `canceled` also ends its sessions and asks the runner to remove the workspace.

## Defer and activate

`defer` remembers the state and the step status, stops the run and closes the request, and puts the task in `backlog`. `activate` restores them. A step that was running waits for a new run. A step that waited on a person opens a new request. A step that checked creates a new check. A backlog task without a remembered state becomes `new`.

## Retry, move and rebind

`retry` and `move` reset the failure count and the visit count of the step and put the task on it. `rebind` ends the sessions, asks the old runner to remove the workspace, sets the binding (or removes it) and puts the task back on its step without a new visit.

## Failed runs

The first failed run of a step repeats. The second moves the task to `needs_attention` with the reason `run_failed`. A run that stopped at a usage limit does not count. A run lost after the runner stayed away is not repeated: the task moves to `needs_attention` with the reason `runner_lost`.

## A changed workflow

When a workflow is replaced, or a project switches its workflow, every active task whose step key is gone moves to `needs_attention` with the reason `step_missing`.

## Events

`GET /api/v1/events` is a stream of server-sent events behind the session check. The event name is one of `task`, `comment`, `session`, `run`, `runner`, `scheduler`, `inbox`, `workflow` and `project`, and the data is `{"id", "task_id", "project_id"}`. A comment line `: keep-alive` goes out every 20 seconds. A client that is too slow loses events and gets one `resync` event: it reads everything again. A write that takes longer than 10 seconds closes the stream. One user can hold 20 streams at once; another one is refused with `rate_limited`. The stream ends when the server shuts down.
