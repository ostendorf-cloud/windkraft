# Windkraft

## Purpose

Windkraft coordinates coding agents on runners you operate. It keeps the questions, decisions and reviews for a change with the task that led to it.

## Users

Developers describe changes, answer questions and review plans. Operators connect runners and choose which repositories and agent programs they can use.

## What it does

In the built-in Default workflow, an agent researches a task you create. If it has questions, the workflow waits for answers before an agent writes the plan. Once the plan is approved, a runner takes the task when it has a free slot. Agents implement the change, review it and check it for security. With matching approvals and public text, the runner opens or reuses the pull request without a model. An agent handles missing information or a rebase. Verified work with no commits can finish here with a reason. Findings can send the change back to implementation. Windkraft waits for CI and squash merges the pull request.

You can let the orchestrator answer questions and approve plans within the limits you set. [Only a person can approve a concept](decisions/0010-a-concept-is-a-task-only-a-person-approves.md).

## What it does not do

The Default workflow ends at merge. Publishing a release, deploying it and verifying the change on the live service are separate from that workflow.

## Basics

- A project connects a repository to a default workflow.
- A task tracks one piece of work and its current step.
- A workflow defines which step follows each outcome. A task keeps the [revision it started with](decisions/0007-a-workflow-has-revisions-and-a-task-keeps-its-own.md).
- A runner connects to the server and runs agents and checks on its host.
- A runner can be rented: a person buys a Hetzner server for some hours with one command, and the server deletes it once its work is pushed.
