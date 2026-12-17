# Workflows

A workflow is an ordered list of steps. A project names one workflow. The shape is `WorkflowWrite` in `api/openapi.yaml`. You can export a workflow as YAML and import it into another instance: `GET /api/v1/workflows/{id}/export` and `POST /api/v1/workflows/import`.

## Rules

The server checks a workflow when you create, replace or import it. A failure answers `validation_failed` with one entry per field in `errors[]`.

| Rule | Field | Code |
|---|---|---|
| A step key is unique in the workflow. | `steps[i].key` | `not_unique` |
| `next`, `done`, `canceled` and `backlog` are not step keys. | `steps[i].key` | `reserved_key` |
| An outcome points at a step key, `next`, `done` or `canceled`. | `steps[i].outcomes[j].to` | `unknown_step` |
| An outcome key is unique in its step. | `steps[i].outcomes[j].key` | `not_unique` |
| An agent step names an agent profile that exists. | `steps[i].agent.agent_profile` | `unknown_agent_profile` |
| An agent step does not define the outcome `blocked`: it is reserved. | `steps[i].outcomes[j].key` | `reserved_key` |
| A step has the object of its type (`agent`, `human`, `check`) and no other. | `steps[i].agent` and so on | `required`, `invalid_format` |
| An approval step has the outcomes `approve` and `reject`, an answers step `answered`, an action step `done`, a check step `ok` and `failed`. | `steps[i].outcomes` | `outcomes_do_not_fit` |
| A queue step has exactly one outcome. | `steps[i].outcomes` | `outcomes_do_not_fit` |
| `skip_without_questions` is only for the kind `answers`. | `steps[i].human.skip_without_questions` | `invalid_format` |

The server writes the defaults of the contract into the stored steps, for example `timeout_seconds` and `skip_for_user_tasks`.

Every agent step accepts the outcome `blocked` without listing it. The agent uses it when it cannot go on: the task needs attention with the reason `agent_blocked`.

The import refuses unknown fields, a second document, anchors and aliases. The JSON routes refuse unknown fields too.

Replace a workflow with the `version` you read. The server answers `conflict` when it changed in between. A task that stands on a step whose key is gone moves to `needs_attention` with the reason `step_missing`. That rule arrives with the tasks.

## Storage

The steps are stored as one JSON document with a `shape` number. A change of the shape of a step raises the number, and the server converts older documents when it reads them.

## The default workflow

At first start, when no workflow exists, the server creates the workflow `Default` and the agent profiles `claude-sonnet` and `claude-opus`. Later starts change nothing, so you can edit or replace them.

| Step | Type | What it does |
|---|---|---|
| Triage | agent | Judges a task an agent created. Skipped for tasks of a person. |
| Triage approval | human | A person approves or rejects that task. Skipped for tasks of a person. |
| Research | agent | Reads the code and the conventions, reports what the task needs and writes the questions a person must answer, or none. |
| Answers | human | A person answers. Skipped when there are no questions. |
| Plan | agent | Writes the plan and replaces the description with it. |
| Plan approval | human | A person approves the plan, or sends it back. |
| Ready | queue | Waits for a free slot. |
| Implement | agent | Implements the plan on the branch of the task. |
| Review | agent | Reviews the change. At most 5 visits. |
| Security | agent | Reviews the change for security. At most 3 visits. |
| Open PR | agent | Pushes the branch and opens the pull request. |
| CI | check | Waits for the checks of the pull request. |
| Merge | check | Squash merges the pull request. |

The prompts of the agent steps are Markdown files in `internal/workflow/defaults/`. The file of a step is joined with the shared sections `common.md`, `suggestions.md` and, for Implement, Review and Security, `conventions.md`. A change to a file reaches only workflows created after it: the prompt is copied into the stored step.
