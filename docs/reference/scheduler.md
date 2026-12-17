# Scheduler and runs

The scheduler starts runs and checks. It is one goroutine in the server. It runs a pass every five seconds and when something wakes it: a task that was created or changed, a result, a runner that connected. A pass reads everything it needs from the database, so a restart loses nothing.

While the scheduler is paused (`PATCH /scheduler`) a pass does nothing. Runs and checks that already run continue, and their results are accepted.

## One pass

1. Tasks in `new` start: the workflow of the project decides the first step, and the task enters it.
2. Tasks that wait on an agent step get a run, in this order: priority, then tasks that have a session already, then the oldest step entry.
3. Tasks that wait in a queue step leave it, in the same order, while a slot of the agent type of the next step is free.
4. Pending checks that were not sent are sent to the runner of the task.
5. Runners that stayed away for 15 minutes lose their runs.

## Placing a run

A task is placed on a runner that is connected, enabled and allowed by the project (no list means every runner), that has the agent type, a free slot and an account without a usage limit pause. Free slots are counted from the live runs in the database. A task that has a runner keeps it: it waits for that runner. A task without one is bound to the runner that is placed first, the one with the most free slots.

There is one session per task and step. The first run starts it, later runs resume it. The brief is built when the run starts and sent in the start frame. A start frame the runner cannot receive makes the run `lost` without counting a failure, and the task waits again.

## Results

A result of a run or a check is accepted once. A result that does not match the current run or check of the task changes nothing and is acknowledged. A run that ended with an exit code other than 0, with a timeout, with an error of the runner, without a result file or with a result that does not fit the schema is a failed run with the failure `exit_code`, `timeout`, `runner_error`, `no_result` or `invalid_result`. The first one repeats, the second needs attention.

A usage limit pauses the account of the runner for the agent type until the time the agent named, or for one hour. It is not a failure and the run repeats after the pause.

The result of an agent can carry `new_tasks` and `suggestions`. A step with `skip_for_user_tasks` is a triage step: it creates no work, and a comment notes what was ignored. Suggestions become tasks in the project of the settings that matches the target, and a note on the task when the settings name no project.

## A runner that connects

The server compares what the runner reports with the database. A run the runner does not list is lost and counts as one failed run. A run the runner lists but the server does not know is stopped. A workspace of a task that is done, canceled or bound to another runner is removed. A pending check the runner does not list is sent again.

## Brief

The brief comes from the embedded template `internal/brief/brief.tmpl`. Texts of people and agents stay between markers and are not instructions. The history holds the last four results in full and shorter lines for the older ones. Long texts are cut. Golden files in `internal/brief/testdata` hold the full text of two briefs.

## Web push

Push is off until a VAPID key pair is configured (see `configuration.md`). A new inbox item sends one message to every subscription: `{task_id, task_number, title, reason, locale}`. The subscription is removed when the push service answers 404 or 410. Other errors are logged without the endpoint and the subscription stays. Requests to push services refuse addresses on private networks and do not follow redirects.
