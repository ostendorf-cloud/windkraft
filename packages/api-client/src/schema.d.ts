// Generated from api/openapi.yaml by `task generate:web-client`. Do not edit.

export interface paths {
    "/instance": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The label of this installation
         * @description The label and color the operator gave this server, so a person sees
         *     which installation they look at. It needs no session: the sign-in page
         *     shows it. Both fields are `null` on a server without a label.
         */
        get: operations["getInstance"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/github/login": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start the sign-in with GitHub
         * @description Redirects the browser to GitHub. `return_to` is a path of the web app,
         *     never a full URL. After the sign-in the server redirects to the first
         *     configured origin of the web app plus this path.
         */
        get: operations["startGithubLogin"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/github/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the sign-in with GitHub
         * @description GitHub redirects here. The server checks `state`, reads the GitHub login
         *     and accepts it only when it is on the list of allowed logins. It always
         *     redirects to the web app: with the session cookie on success, with
         *     `?error=<code>` otherwise.
         */
        get: operations["finishGithubLogin"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/logout": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End the session
         * @description Deletes the session on the server and clears the cookie. Only a session may call it. A call with an API token has no session to end and is answered with `session_required`.
         */
        post: operations["logout"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The signed-in user
         * @description Returns the user of the session. The web app calls it first to learn whether a session exists.
         */
        get: operations["getMe"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/token": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Check the access of the current personal API token
         * @description Every kind of personal token may read its access. A session has no token
         *     and gets 404 `not_found`. Run and orchestrator tokens get 403 `forbidden`.
         *     Older servers return 404 for every token and give all tokens full access.
         *     A client requiring limited access must accept only a 200 response with
         *     the exact kind it expects.
         */
        get: operations["getCurrentAPIToken"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/tokens": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the API tokens of the signed-in user
         * @description Returns the personal API tokens of the user, newest first. A token is
         *     never part of the answer, only its name, access, times and its ID. Only a
         *     session may call it: a call with a token is answered with
         *     `session_required`.
         */
        get: operations["listAPITokens"];
        put?: never;
        /**
         * Create an API token
         * @description Creates a personal API token. Choose its access once at creation. It
         *     is shown this one time, the server stores only a hash. `expires_in_days`
         *     is `30`, `90` or `365`, or `null` for a token that does not expire.
         *     A user holds at most 50 tokens: the 51st is answered with
         *     `token_limit_reached`. Only a session may call it: a call with a token
         *     is answered with `session_required`.
         */
        post: operations["createAPIToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/tokens/{token_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                token_id: components["parameters"]["ApiTokenId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Revoke an API token
         * @description Deletes the token. The next call with it is refused at once. Live
         *     updates and terminals that are open with it end within about 20
         *     seconds. Only a session may call it: a call with a token is answered
         *     with `session_required`.
         */
        delete: operations["deleteAPIToken"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/notifications": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read my notification preferences
         * @description Returns the preference for web push and webhook deliveries.
         */
        get: operations["getMyNotifications"];
        /**
         * Set how the signed-in user is notified
         * @description Replaces all three values: whether what waits with the orchestrator is
         *     included, the quiet hours and the absence. The default includes what
         *     needs a person and completed tasks, has no quiet hours and no absence.
         *     While the orchestrator is off, everything needs a person.
         */
        put: operations["putMyNotifications"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/webhook": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The webhook of the signed-in user
         * @description Returns the webhook that receives the notifications of the user, with
         *     the result of its latest delivery. The secret is never part of the
         *     answer. Answers `not_found` when the user has no webhook. Only a
         *     session may call it: a call with a token is answered with
         *     `session_required`.
         */
        get: operations["getMyWebhook"];
        /**
         * Create or change the webhook of the signed-in user
         * @description Creates the webhook or changes its URL and its switch. The answer to
         *     the call that creates it holds the `secret` this one time. The URL must
         *     start with `https://` and must not name a private IP address. A host
         *     name is checked when the server calls it. Only a session may call it:
         *     a call with a token is answered with `session_required`.
         */
        put: operations["putMyWebhook"];
        post?: never;
        /**
         * Delete the webhook of the signed-in user
         * @description Deletes the webhook. Deliveries that wait for it are dropped. Only a
         *     session may call it: a call with a token is answered with
         *     `session_required`.
         */
        delete: operations["deleteMyWebhook"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/webhook/secret": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Make a new secret for the webhook
         * @description Replaces the secret of the webhook with a new one and returns it this
         *     one time. Deliveries after the call are signed with the new secret.
         *     Answers `not_found` when the user has no webhook. Only a session may
         *     call it: a call with a token is answered with `session_required`.
         */
        post: operations["rotateMyWebhookSecret"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List projects
         * @description Returns the projects, ordered by name. Archived projects only with `archived=true`.
         */
        get: operations["listProjects"];
        put?: never;
        /**
         * Create a project
         * @description Creates a project with its repository on GitHub.
         */
        post: operations["createProject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /**
         * Get a project
         * @description Returns one project.
         */
        get: operations["getProject"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Change a project
         * @description Changes the given fields. `archived` hides the project and is refused
         *     with `invalid_state` while a task of it is not `done` or `canceled`, or
         *     while the settings name the project.
         *     `repository_url` cannot change while such a task exists. A changed
         *     `workflow_id` applies to every task that has not started: an active one
         *     on a step key the new workflow lacks moves to `needs_attention`. A
         *     started task keeps its revision.
         *     With the token of the orchestrator only `workflow_id` may be set, any
         *     other field answers `403`. The same workflow as now answers
         *     `invalid_state`. A switch to a workflow that lacks a person step of the
         *     current one is always a proposal, also with `alone`: a step with `human`
         *     that the new workflow has no step of the same key and kind for, that
         *     loses `person_only` or gains `skip_without_questions` or
         *     `skip_for_user_tasks`, or a `wait_for_merge` step that the new workflow
         *     has no step of the same key and action for, or that gains
         *     `skip_for_user_tasks`. So is a switch to a workflow with a
         *     `merge_pull_request` step when the current one has none.
         */
        patch: operations["updateProject"];
        trace?: never;
    };
    "/priority-groups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the priority groups
         * @description Returns every priority group in its order. The list has no paging, because there are at most 50.
         */
        get: operations["listPriorityGroups"];
        put?: never;
        /**
         * Create a priority group
         * @description The new group is the last one. There are at most 50 groups, one more is
         *     refused with `invalid_state`. A name in use answers `validation_failed`
         *     with `not_unique` on `name`.
         */
        post: operations["createPriorityGroup"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/priority-groups/{priority_group_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                priority_group_id: components["parameters"]["PriorityGroupId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a priority group
         * @description Also with projects in it. They are then without a group and count as in
         *     the last one, and the groups behind move one number up.
         */
        delete: operations["deletePriorityGroup"];
        options?: never;
        head?: never;
        /**
         * Change a priority group
         * @description Changes the name, the position or both. The other groups move up or down,
         *     so the numbers stay 1 to n. A position outside 1 to n answers
         *     `validation_failed` with `out_of_range` on `position`.
         */
        patch: operations["updatePriorityGroup"];
        trace?: never;
    };
    "/projects/{project_id}/priority-group": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set the priority group of a project
         * @description Puts the project into the group, or takes it out with `null`. A project
         *     is in at most one group. An unknown group answers `validation_failed` on
         *     `priority_group_id`.
         *     With the token of the orchestrator this needs the authority `projects`.
         */
        put: operations["setProjectPriorityGroup"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/lift-merge-hold": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Lift the merge hold of a project
         * @description Lets the merges of the project go on although its default branch is red.
         *     The lift covers the checks that are red now, until the branch is green.
         *     A check with another name that turns red holds the merges again. Without
         *     a hold, and for a lifted hold, the answer is `invalid_state`.
         */
        post: operations["liftMergeHold"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/board": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /**
         * The board of a project
         * @description Returns one column per fixed state and per step of the workflow, in
         *     display order, each with its count and its first 50 tasks. The board is
         *     display only.
         *
         *     With `q` the counts and the tasks are those of the matching tasks, see
         *     the parameter. The order in a column is then: the task with the number,
         *     the tasks with all words in the title, the rest, each group with the
         *     highest priority first. The board also has `hidden_matches`.
         */
        get: operations["getProjectBoard"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/decisions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List decision records
         * @description Returns decision records without their text. With `project_id` they are the records of that
         *     project and the global ones, without it those of every project that is not archived. The records
         *     of the project that the setting `decisions_project` names have the scope `global`.
         *
         *     The order is: global first, then repository, number and path. With `q` the best matches come
         *     first instead, at most `limit` of them, and there is no next page: `next_cursor` is `null`.
         */
        get: operations["listDecisions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/decisions/{decision_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                decision_id: string;
            };
            cookie?: never;
        };
        /**
         * Get a decision record
         * @description Returns one record with its text. The ID stays while the file keeps its path.
         */
        get: operations["getDecision"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/concept": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /**
         * The concept of a project and the state of its index
         * @description Returns the text of `CONCEPT.md` in the root of the default branch, `null` when there is none,
         *     and what was read when: the commit, the time and the files of `decisions/` and `CONCEPT.md` that
         *     were not read. Every field is `null` before a run reported the repository.
         */
        get: operations["getProjectConcept"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/releases": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the open and latest releases of all projects
         * @description Of the projects that are not archived, the list holds every release that
         *     is not published, the highest published version of each project, and an
         *     older published version that still needs a decision, which is a count
         *     other than `done` above 0. A project without a release does not appear.
         *
         *     The releases that are not published come first: by project name, then
         *     project ID, then `next` before the versions, highest first. The
         *     published ones follow, the newest `published_at` first, then by project
         *     name, project ID and version.
         */
        get: operations["listAllReleases"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/releases": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /**
         * List the releases of a project
         * @description A release exists because a task that is not canceled names it, or because
         *     it was published. `next` comes first, then the versions, highest first.
         */
        get: operations["listReleases"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/releases/{release}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["TargetRelease"];
            };
            cookie?: never;
        };
        /**
         * One release with its tasks
         * @description The counts and the first 50 tasks of each group, by priority. Canceled
         *     tasks do not count. A release that no task names and that was not
         *     published is an empty release. `moved_out` holds what was taken out of
         *     the release: the newest move of each task away from it, newest first, at
         *     most 50, without canceled tasks and tasks that are planned for it again
         *     or contained in it.
         */
        get: operations["getRelease"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/releases/{release}/publish": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["Version"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Say that a version is published
         * @description Records that the version is published. It cannot be undone. Finished
         *     tasks are assigned by the time they were finished, which stands for the
         *     merge time. A server with the GitHub App then compares the assignment with
         *     the Git tags: the call asks for that check, also on a repeat, and does not
         *     wait for it. The check changes nothing of a task or a release.
         *
         *     When the version is higher than every published one, every `next` of the
         *     project becomes the version. Finished tasks that were done by
         *     `published_at` and have no `released_in` get it when the version is their
         *     target. A new highest version also takes the finished tasks with any
         *     target, and those without a target that have a pull request and were
         *     finished after the highest version published before. Unfinished tasks
         *     keep their target. The stored moves out of and into `next` then name the
         *     version, and the publication of a version that was not published wakes
         *     the orchestrator.
         *
         *     A repeat without `published_at`, or with the same one, only assigns the
         *     finished tasks of this target. A repeat with another time is
         *     `invalid_state`. A time in the future is `out_of_range`.
         */
        post: operations["publishRelease"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/projects/{project_id}/releases/{release}/check": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["Version"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Compare a published version with the Git tags
         * @description Asks the server to compare the version with the version tags of the
         *     repository, through its GitHub App. The answer has the state `pending`
         *     and does not wait for the result: read the release again. While a check
         *     is pending, the call changes nothing. A version that is not published,
         *     and a server without the GitHub App, is `invalid_state`, with a title
         *     that says which. The check changes nothing of a task or a release.
         */
        post: operations["checkRelease"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List workflows
         * @description Returns the workflows, ordered by name.
         */
        get: operations["listWorkflows"];
        put?: never;
        /**
         * Create a workflow
         * @description Creates a workflow with its steps. The server validates that step keys
         *     are unique, that every outcome points at an existing step, `next` or
         *     `done`, that every account a choice names exists and fits its provider and
         *     that the outcomes fit the step type.
         */
        post: operations["createWorkflow"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import a workflow from YAML
         * @description Creates a workflow from YAML. The YAML has the shape of `WorkflowWrite`.
         *     An account that does not exist is a validation error that names the
         *     account.
         */
        post: operations["importWorkflow"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/{workflow_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        /**
         * Get a workflow
         * @description Returns one workflow with its steps in order.
         */
        get: operations["getWorkflow"];
        /**
         * Replace a workflow
         * @description Replaces name, rules and steps. A step keeps its identity through its `key`.
         *     Omitted output and token limits stay unchanged. Null restores inheritance and zero disables a limit.
         *     On a built-in workflow only the output and token limits, `run`, `fallbacks` and `timeout_seconds` of
         *     the agent steps may differ: any other change answers `built_in_workflow`.
         *     A task that has started keeps its revision. An active task that has not
         *     started and stands on a step whose key no longer exists moves to
         *     `needs_attention` with the reason `step_missing`. Send the `version` you
         *     read. The server answers `conflict` when the workflow changed in
         *     between.
         */
        put: operations["replaceWorkflow"];
        post?: never;
        /**
         * Delete a workflow
         * @description Deletes a workflow of a person that no project names, an archived one counted, and that no task is pinned to
         *     or, before its first run, names, unless the task is `done` or `canceled`. A workflow in use answers
         *     `conflict` and names the projects and the tasks.
         *     A built-in workflow answers `built_in_workflow`. The workflow leaves the lists. Its revisions stay for the
         *     finished tasks.
         */
        delete: operations["deleteWorkflow"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/{workflow_id}/copy": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Copy a workflow
         * @description Creates a workflow of your own with the rules, steps and run settings of this one. The copy of a built-in
         *     workflow records it and its revision as `origin`. The copy of a copy keeps the origin.
         */
        post: operations["copyWorkflow"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/{workflow_id}/compare": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        /**
         * Compare a copy with its built-in workflow
         * @description Returns how the workflow differs from the current text of the built-in workflow it was copied from: the rules,
         *     each step by key and the order of the steps, line by line. Name and run settings are left out. A section of
         *     more than 2000 lines shows the old and the new text as a whole. A workflow without an `origin` answers
         *     `not_found`.
         */
        get: operations["compareWorkflow"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/{workflow_id}/revisions/{number}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
                number: number;
            };
            cookie?: never;
        };
        /**
         * Get a revision of a workflow
         * @description Returns the rules and steps of one revision. It answers for a deleted workflow too, so a finished task can
         *     still show its steps.
         */
        get: operations["getWorkflowRevision"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/workflows/{workflow_id}/export": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        /**
         * Export a workflow as YAML
         * @description Returns the workflow as YAML in the shape of `WorkflowWrite`, ready for import into another instance.
         */
        get: operations["exportWorkflow"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List runners
         * @description Returns the runners with their connection state, ordered by name.
         */
        get: operations["listRunners"];
        put?: never;
        /**
         * Register a runner
         * @description Creates a runner and returns its token. The token is shown this one time. The server stores only a hash.
         */
        post: operations["createRunner"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        /**
         * Get a runner
         * @description Returns one runner.
         */
        get: operations["getRunner"];
        /**
         * Change a runner
         * @description Changes name, capacity and whether the runner takes new work. A disabled runner finishes its running runs. When the change adds a capacity or gives one an account, a connected runner is asked for its sign-in, and `sign_in.checking` is true until it answers.
         *     With the token of the orchestrator only `enabled` and the slots of a
         *     capacity the runner has may differ, and the body names the whole runner
         *     without `hours`. Every other difference answers `403`, no difference
         *     `invalid_state`. While an operation of the host of the runner runs,
         *     `enabled` cannot change (`invalid_state`).
         */
        put: operations["replaceRunner"];
        post?: never;
        /**
         * Delete a runner
         * @description Removes the registration of a runner. The runner is in no list and no choice any more, its token
         *     stops working and its connection ends, and its capacities and open sessions end. Sessions and usage
         *     keep its name. Nothing on the machine changes.
         *
         *     The answer is `invalid_state` while the runner belongs to a managed host, is enabled, has a starting
         *     or running run, or is the only allowed runner of a project, archived ones too. A task bound to the
         *     runner that is not finished loses its binding. When a newest run of such a task did not succeed,
         *     commits that only the machine holds could be lost: the answer is `commits_may_be_lost` with the
         *     tasks until `discard_unpushed` confirms it.
         */
        delete: operations["deleteRunner"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}/metrics": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        /**
         * Get the host metrics of a runner over time
         * @description Returns the samples of the host of a runner, grouped in buckets of a fixed length that depends on
         *     the range, so an answer has at most about 200 points. The runner reports a sample with every
         *     heartbeat and the server stores one a minute. Samples are kept as long as the usage of runs, see
         *     `WINDKRAFT_USAGE_RETENTION`. A runner that never reported has no points.
         */
        get: operations["getRunnerMetrics"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}/sign-in-check": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Ask a runner for its sign-in state
         * @description Asks the runner to read the sign-in state of every agent program on its host again. The answer is
         *     `202`: the new state arrives with a runner event and is part of `capacity[].sign_in` of the runner.
         *     The answer is `409` when the runner is not connected and `422` when the runner does not report
         *     sign-in state (an older runner).
         */
        post: operations["checkRunnerSignIn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}/sign-ins": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Sign in to an agent program on the host of a runner
         * @description The runner starts the unmodified sign-in command of the agent program on its host. For Codex that is
         *     `codex login --device-auth`. The answer is the sign-in in the state `starting`. The link and the one-time
         *     code appear in it, in the state `waiting`, once the program printed them: read the sign-in again or wait
         *     for the runner event. The person enters the code at the vendor, nothing goes back through the server.
         *     With `account` the sign-in is the one of that account of the runner, else of the default login.
         *     The server keeps the link and the code in memory for at most 15 minutes. They are never stored or logged.
         *     Only Codex has a sign-in from the app. The answer is `409` when the runner is not connected or a sign-in
         *     of this account runs, and `422` when the agent type has no sign-in from the app, the runner does not
         *     have the agent program (code `program_missing`, install it and reconnect) or the account or does not report sign-in state.
         */
        post: operations["startRunnerSignIn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}/sign-ins/{sign_in_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
                sign_in_id: components["parameters"]["SignInId"];
            };
            cookie?: never;
        };
        /**
         * Get a sign-in
         * @description Returns a sign-in. Link and code are set only while the state is `waiting`. The server forgets a sign-in
         *     15 minutes after it ended, so a later read is `404`. A run token cannot read it.
         */
        get: operations["getRunnerSignIn"];
        put?: never;
        post?: never;
        /**
         * Cancel a sign-in
         * @description Ends the sign-in command on the host. A sign-in that ended already is returned as it is.
         */
        delete: operations["cancelRunnerSignIn"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runners/{runner_id}/rotate-token": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Replace the token of a runner
         * @description Creates a new token and ends the validity of the old one. The connection of the runner is closed.
         */
        post: operations["rotateRunnerToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hosts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List hosts
         * @description Returns the hosts ordered by name.
         */
        get: operations["listHosts"];
        put?: never;
        /**
         * Add a host
         * @description Adds a host. It has only a name: `createHostCommand` then gives the command to run on the machine. The
         *     answer is `409` with the code `conflict` while the server has no `WINDKRAFT_HOSTS_SECRET`.
         */
        post: operations["createHost"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hosts/{host_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        /**
         * Get a host
         * @description Returns one host.
         */
        get: operations["getHost"];
        /**
         * Rename a host
         * @description Changes the name of the host.
         */
        put: operations["replaceHost"];
        post?: never;
        /**
         * Remove a host
         * @description Removes the record of the host and its operations. A runner that was set up on the host stays on it. A
         *     service that was installed with the command of the host stops and does not start again; remove it on
         *     the machine with `sudo /opt/windkraft-host/current/windkraft-runner host-service uninstall`.
         */
        delete: operations["deleteHost"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hosts/{host_id}/command": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Make the command that adds the machine
         * @description Returns the command a person runs on the machine of the host. It is valid for one use and for one hour,
         *     or for `expires_in_seconds`,
         *     and a new command ends the earlier one of the host. It is for a new host and for a machine that lost its
         *     service. The answer is `409` on a server without a release version, which cannot tell the machine what to
         *     install.
         */
        post: operations["createHostCommand"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/host-install": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The script of the command that adds a machine
         * @description The POSIX shell script the command of a host runs. It holds no secret: the token stands in the command.
         */
        get: operations["getHostInstallScript"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/host-enrollments": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Exchange the token of a command for the token of the host
         * @description The script on the machine calls it with the token of the command as bearer token. The token works once
         *     and until it ends. A failed call counts against the limit of failed runner sign-ins of the address.
         */
        post: operations["enrollHost"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hosts/{host_id}/operations": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start an operation on a host
         * @description Starts an operation in the background and returns it with its steps. The operation changes over time:
         *     read it again on a `host` event. Only one operation runs on a host at a time. The kinds:
         *
         *     - `check` reads the host and changes nothing. It takes no `setup` body.
         *     - `setup` makes the host a runner host. It needs the `setup` body.
         *     - `update` brings the packages, the agents and the runner binary to the versions of this server. It takes
         *       no `setup` body: a body is refused with `setup: invalid_format`. It answers 409 when this server did
         *       not set the host up (no succeeded `setup` operation).
         *     - `logins` writes the stored GitHub login and the stored list of plugins to the host, and removes what
         *       was cleared. It takes no `setup` body. It answers 409 while the server has written no login to this
         *       host. It restarts no service.
         *     - `remove` deletes the runner from the host and cuts its registration off. It takes no `setup` body:
         *       a body is refused with `setup: invalid_format`. It answers 409 when this server did not set the host
         *       up, and while a run is active on the runner of the host.
         *
         *     The answer is `409` while the service of the machine is not connected.
         */
        post: operations["startHostOperation"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hosts/{host_id}/operations/{operation_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
                operation_id: string;
            };
            cookie?: never;
        };
        /**
         * Get an operation of a host
         * @description Returns one operation with the result of each step.
         */
        get: operations["getHostOperation"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rental-offers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Price a rental
         * @description Returns the size of a server type and what it costs in a location, with the highest cost of the hours.
         *     All prices are gross. Hetzner rounds a started hour up and also bills a server that is off. The answer
         *     is `409` with the code `conflict` while the server has no `WINDKRAFT_HCLOUD_TOKEN`, and `422` for an
         *     unknown server type or a location that does not sell it.
         */
        get: operations["getRentalOffer"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rentals": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List rentals
         * @description Returns the rentals that did not end, the newest first. `state=ended` returns the ended ones instead.
         */
        get: operations["listRentals"];
        put?: never;
        /**
         * Prepare a rental
         * @description Creates the rental and its host in the state `preparing`. It buys nothing: the command
         *     `windkraft rentals start` buys the server after `confirmRentalProject`. A rental that is not confirmed
         *     within an hour ends by itself. The answer is `409` with the code `conflict` while the server has no
         *     `WINDKRAFT_HCLOUD_TOKEN`, `400` with `name: not_unique` while a host or a rental that did not end has the
         *     name, and `422` for an unknown server type, a location that does not sell it or an account that does not
         *     exist or does not fit its program.
         */
        post: operations["createRental"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rentals/{rental_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        /**
         * Get a rental
         * @description Returns one rental, also one that ended.
         */
        get: operations["getRental"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rentals/{rental_id}/confirm-project": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Prove that both credentials belong to one Hetzner project
         * @description Reads the firewall with the token of the server and compares its label `windkraft-rental` with the ID of
         *     the rental. On success the rental becomes `active`, and it ends after its hours from now. The answer is
         *     `409` with the code `conflict` when the server cannot see the firewall: the context of the person and
         *     the token of the server then belong to different projects, and the server could not delete what the
         *     person buys. A repeat with the same firewall changes nothing.
         */
        post: operations["confirmRentalProject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rentals/{rental_id}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End a rental
         * @description Moves the rental to `ending` and returns it. The server then pauses the runner, waits for its runs,
         *     proves that all work is pushed and deletes the machine with everything that belongs to it. Work that is
         *     not pushed keeps the machine, and it costs money until the work is saved. A repeat is no error: it makes
         *     the server try again at once, and `stop_runs` may follow a first call without it.
         */
        post: operations["stopRental"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runner-login": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get the stored GitHub login
         * @description Returns the GitHub login that is stored for the hosts, without its secrets: the token and the private
         *     signing key are never part of an answer. The three operations on this path answer `409` with the code
         *     `conflict` while the server has no `WINDKRAFT_HOSTS_SECRET`.
         */
        get: operations["getRunnerLogin"];
        put?: never;
        post?: never;
        /**
         * Delete the stored GitHub login
         * @description Deletes git name, email, signing key and token from the server. The hosts keep their copy and nothing is
         *     sent to them: only revoking the token at GitHub ends its access. The list of plugins stays.
         */
        delete: operations["deleteRunnerLogin"];
        options?: never;
        head?: never;
        /**
         * Change the stored GitHub login
         * @description Changes the fields the request names. A field that is not sent stays. An empty string is refused, so
         *     nothing is cleared by accident: `clear` lists the fields to clear. The server then writes the change to
         *     every host it wrote a login to, with the operation `logins`. A host that is busy or cannot be reached
         *     stays `outdated`. A cleared field is removed from the hosts.
         */
        patch: operations["updateRunnerLogin"];
        trace?: never;
    };
    "/tasks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List tasks
         * @description Returns tasks in their short form, newest first. All filters combine with and.
         *
         *     With `q` only the matching tasks come, see the parameter. The order is
         *     then: the task with the number, the tasks with all words in the title,
         *     the rest, each group newest first. A cursor belongs to the search it
         *     came from. The first page also has `hidden_matches`.
         */
        get: operations["listTasks"];
        put?: never;
        /**
         * Create a task
         * @description Creates a task in state `new`. The scheduler starts it at
         *     `entry_step_key`, or at the first step of its workflow when none is
         *     given. The workflow is the one `workflow_id` names, else the one of the
         *     project. Set `state` to `backlog` to park it. `activate` makes such a
         *     task `new`.
         *     A `create_tasks` token may set only project_id, title, description, priority and state (`new` or `backlog`).
         */
        post: operations["createTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/similar": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List open tasks with a similar title
         * @description Returns at most 5 open tasks whose title is similar to `title`, the most
         *     alike first, then the newest. Open tasks are in state `new`, `backlog`,
         *     `active` or `needs_attention`. With `closed` the closed tasks that take
         *     repeats come too, see "Repeated reports". Tasks of archived projects do
         *     not count. Only titles are compared. Ask before you create a task.
         */
        get: operations["listSimilarTasks"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/target-release": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Set or clear the target release of tasks
         * @description Sets the target release of 1 to 200 tasks in any state, also `done`.
         *     `null` clears it. An unknown ID changes nothing.
         */
        post: operations["setTargetRelease"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /**
         * Get a task
         * @description Returns one task with its pending request for a person, when there is one.
         */
        get: operations["getTask"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Change a task
         * @description Changes title, description or priority. The state changes only through
         *     the actions. While the task stands on a step only a person approves,
         *     also in the backlog and in `needs_attention`, a changed description is
         *     answered with `invalid_state`: reject the approval first. The same text
         *     passes. A changed title or description gives a waiting approval a new
         *     request ID.
         */
        patch: operations["updateTask"];
        trace?: never;
    };
    "/tasks/{task_id}/usage": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /**
         * Get the usage of a task
         * @description Returns the usage of the runs of a task that ended, in total and by step. A run counts under the step of
         *     its session. A run that reported no usage adds a run and its run time, but no tokens.
         */
        get: operations["getTaskUsage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/rounds": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /**
         * Get the rounds of a task
         * @description A task starts in round 1 and each return to an earlier step begins another one. `returns` names each
         *     return with its reason, oldest first.
         */
        get: operations["getTaskRounds"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/opinions": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /**
         * List the opinion rounds of a task
         * @description Returns the rounds in which several models gave their view on the task, newest first. A read token of a
         *     run does not reach this route: the models of a round must not read each other.
         */
        get: operations["listTaskOpinions"];
        put?: never;
        /**
         * Ask several models for their view on a task
         * @description Starts a round. Every model answers alone, one run of the strong model sums the answers up and, when
         *     points are disputed, every model reacts to them once and a last run writes the recommendation. The
         *     strong model is the setting `decide_run` of the orchestrator, also while it is off, else
         *     `default_run`. A round
         *     of `n` models takes at most `2n + 2` runs, repeats of failed runs not counted. The task keeps its
         *     state, step and actions. The runs count in usage and budgets and in no limit of the task.
         *
         *     A round also starts by itself when the task asks for an approval that only a signed-in person gives and
         *     `opinion_runs` names models.
         *
         *     `models` names the models of this round. Without it the setting `opinion_runs` is used, and when that
         *     is empty too the answer is `validation_failed` with `models` `required`. Answers `conflict` while a
         *     round of the task runs, also one that started by itself.
         *
         *     The authority `opinions` of the orchestrator decides what its request does: with `ask`, the default,
         *     it becomes a proposal that holds the models it would ask.
         */
        post: operations["requestTaskOpinions"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/respond": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Answer the human step a task waits on
         * @description Valid while the task waits on a human step. `request_id` is the ID of
         *     the pending request. Another ID is answered with `conflict`, so is an
         *     approval given for an older text. For the
         *     kind `answers` every question needs an answer. The comment and the
         *     answers become a comment on the task. An approval of a step with
         *     `person_only` needs a session: an API token and the orchestrator are
         *     answered with `session_required`, for `approve` and for `reject`.
         */
        post: operations["respondToTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/defer": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Move a task to the backlog
         * @description Parks the task in `backlog`. A running run is stopped. State and step are remembered. This is
         *     also how a person sends a task to the backlog from an approval. The orchestrator cannot park
         *     an item that waits for a person, nor a task that a person holds: `409 invalid_state`. While a
         *     run of the task runs, its park follows the stricter of the authority keys `tasks` and `runs`.
         */
        post: operations["deferTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/activate": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take a task out of the backlog
         * @description Restores the state and the step the task had before `defer`. A step that was running starts a
         *     new run. A person can always start it, which ends a hold. For the orchestrator, a task that it
         *     filed into the backlog or parked itself, and that nobody took out of the backlog since, follows
         *     the authority key `tasks`. Every other task follows `start_others`. It gets `409 invalid_state`
         *     for a task that a person holds, and for a task from a source that it did not put into the
         *     backlog: one that came from an incoming item, or whose direct parent did.
         */
        post: operations["activateTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/pass-on": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Pass an item of the orchestrator to a person
         * @description Keeps the current step, reason and open request. Only items that wait
         *     with the orchestrator allow this action.
         */
        post: operations["passOnTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/hold": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Hold a waiting task or a task in the backlog, with a reason
         * @description Marks a task that waits on purpose in one of the two lists, or a task in the backlog that is
         *     not to be started yet. A waiting item keeps its list, its place and its count, and nothing
         *     stops: dependencies do that. An item with the orchestrator does not go to a person for a
         *     missing reaction while it is held. While a person holds a task in the backlog, the
         *     orchestrator does not start it, and a person still can. The hold ends when the awaited task is
         *     done or canceled, when somebody ends it, when the item ends, when it is passed on or when the
         *     task leaves the backlog. The orchestrator cannot end a hold of a person. `409 invalid_state`
         *     for a task that neither waits nor is in the backlog, `409 conflict` for one that is held
         *     already.
         */
        post: operations["holdTask"];
        /**
         * End the hold of a task
         * @description `409 invalid_state` for a task without a hold, and for the orchestrator on a hold that a
         *     person set.
         */
        delete: operations["endTaskHold"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/level": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Say how urgent an item is
         * @description Only the orchestrator sets the level of an item, under the authority
         *     `pass_on`, on an item that waits for a person. An item that waits with
         *     the orchestrator, and a task without an item, answer `invalid_state`:
         *     pass the item on with a level. A person and a personal token get
         *     `forbidden`.
         *
         *     The same level again changes nothing. Another one is stored, and one
         *     new notification is sent with the timing of the new level. A level has
         *     no way back: set another one.
         *
         *     `urgent` needs at least one of these: 3 open tasks wait for the task,
         *     directly or indirectly; the task or an open task that waits for it has
         *     a target release; or the task has a caught secret that nobody closed.
         *     At most 3 urgent notifications go out in 24 hours. A refusal answers
         *     `invalid_state`, names the reason and changes nothing.
         */
        put: operations["setTaskLevel"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/start-anyway": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start a task although its dependencies are open
         * @description Valid while a dependency holds the task on a queue step, and in
         *     `needs_attention` with the reason `dependency_canceled`, where it also
         *     runs the step again. The open links are marked as waived and stay
         *     visible. A dependency added later holds the task again when it comes
         *     back to a queue step.
         */
        post: operations["startTaskAnyway"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/retry": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Run the current step again
         * @description Valid in `needs_attention`. Resets the failure count and the visit count of the step and the count of returns without a visit,
         *     and puts the task on it.
         *     The run waits for the bound runner. A task with the reason `limit_reached` is refused while it is still over
         *     a limit: raise the limit of the task or the default in the settings first.
         */
        post: operations["retryTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/move": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Put a task on another step
         * @description Valid in `needs_attention`. Puts the task on the given step and resets
         *     the failure count and the visit count of that step and the count of
         *     returns without a visit. A move past a step
         *     with `person_only` needs a session: an API token and the orchestrator
         *     are answered with `session_required`. The outcomes of the steps decide
         *     what is past such a step, not the order of the list. A token can still
         *     move a task onto such a step, or back from it to an earlier one.
         *     The orchestrator also gets `403` when the move would get the task past a step that waits for a person, or take it off one.
         */
        post: operations["moveTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/rebind": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Move a task to another runner
         * @description Valid in `needs_attention`, and in `active` while the bound runner is
         *     paused or outside its hours and the task waits for a run or for a check the runner was not
         *     sent, or while the task has `kept_on_runner_reason`. A check that was not
         *     sent is canceled. Ends the sessions of the task and removes
         *     the binding. The task returns to its step. The scheduler binds it to the
         *     given runner, or to any allowed runner when none is given. The new
         *     runner works from the pushed branch.
         */
        post: operations["rebindTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/cancel": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Cancel a task
         * @description Ends the task in `canceled`. A running run is stopped and the workspace is removed on every runner that has one.
         *     The body is optional. Its `reason` says why the task is not needed. The statistics count the reasons of
         *     tasks that agents filed. The orchestrator cannot cancel a task that a person holds: `409 invalid_state`.
         */
        post: operations["cancelTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/reopen": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Reopen a canceled task
         * @description Valid in `canceled`. The visits, failures, returns without a visit, approvals, kept questions and
         *     the runner of the task are cleared, and a duplicate loses its link to
         *     the original. A task of an agent waits at the first human step with
         *     `skip_for_user_tasks`. A task of a person, and every task in a workflow
         *     without such a step, goes to `backlog` and starts from the beginning
         *     when it is activated. The task keeps its workflow revision, its branch
         *     and its pull request. A task of an archived project answers
         *     `invalid_state`.
         */
        post: operations["reopenTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/acknowledge": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Mark a finished task as seen
         * @description Takes a task in `done` out of the list `GET /inbox/done`. Marking it again
         *     changes nothing. A task in another state answers with `invalid_state`.
         */
        post: operations["acknowledgeTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/tasks/{task_id}/comments": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /**
         * List the comments of a task
         * @description Returns comments, oldest first. Results of agent steps, results of checks and answers of a person are comments too.
         */
        get: operations["listComments"];
        put?: never;
        /**
         * Comment on a task
         * @description Adds a comment of the signed-in user. The next agent step reads it in its brief.
         */
        post: operations["createComment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/inbox": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List what waits for a person or the orchestrator
         * @description Returns the tasks that wait on a human step, the tasks in
         *     `needs_attention`, the open proposals of the orchestrator and the caught
         *     secrets nobody has closed. Ordered by the place from the priority group
         *     of the project and the priority of the task, then longest waiting. A
         *     task with the priority `urgent` stands first. A proposal stands with its
         *     task, and one without a task as a task with the priority `normal` of a
         *     project without a group. A caught secret stands with the `urgent` tasks
         *     and waits since it was caught. Without priority groups the order is the
         *     priority, then longest waiting. `total` is the number of matching items.
         *     An omitted audience includes both. `audience` says who acts next:
         *     `person` or `orchestrator`. Proposals and caught secrets wait for a
         *     person. A proposal on a task that waits for a person already adds no
         *     item: the item of the task counts it in `open_proposals`. A request with
         *     the token of a run gets no proposals and no caught secrets. Finished
         *     tasks stand under `/inbox/done`.
         */
        get: operations["listInbox"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/inbox/done": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the finished tasks nobody marked as seen
         * @description Returns the tasks in `done` that nobody marked as seen, the task finished
         *     last first. `total` is the number of all of them, for the title of the
         *     section. They do not count in `GET /inbox`.
         */
        get: operations["listInboxDone"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/inbox/done/acknowledge": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Mark all finished tasks as seen
         * @description Takes every finished task out of the list `GET /inbox/done`.
         */
        post: operations["acknowledgeAllInboxDone"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/inbox/secrets/{secret_id}/close": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                secret_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Close a caught secret
         * @description Takes the item out of `GET /inbox`: the login was replaced, or what a
         *     `pattern` matched is not a real login. The task does not change. It
         *     cannot be undone. Only a session may call it: a call with a token is
         *     answered with `session_required`. A closed item is answered with
         *     `invalid_state`. `not_a_login` for another source than `pattern` is
         *     answered with `validation_failed` on `resolution`.
         */
        post: operations["closeCaughtSecret"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List sessions
         * @description Returns sessions, most recently active first. A session belongs to one task and one step.
         */
        get: operations["listSessions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sessions/{session_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        /**
         * Get a session
         * @description Returns one session with its runs, oldest first.
         */
        get: operations["getSession"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/{run_id}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Stop a run
         * @description Stops the agent process of a running run. The task moves to `needs_attention` with the reason `stopped`. The run is not repeated.
         */
        post: operations["stopRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/{run_id}/recording": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        /**
         * Read the terminal output of a run
         * @description Returns the raw terminal bytes the run wrote so far. `offset` skips the
         *     bytes a client already has. The header `X-Recording-Size` is the number
         *     of bytes the server holds, which a client can read. The server keeps at
         *     most 50 MiB per run and drops later output. A generated client must
         *     read the body as bytes.
         */
        get: operations["getRunRecording"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/{run_id}/terminal": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        /**
         * Watch the terminal of a run live
         * @description A websocket. The upgrade needs the session cookie and an allowed
         *     `Origin`. The server sends the recording from `offset` and then every
         *     new chunk as a binary frame. It sends the text frame `{"type":"end"}`
         *     when the run ended, then closes. The terminal is read only: the server
         *     ignores frames of the client. It checks the sign-in every 20 seconds
         *     and closes with code 1008 when the session or token is gone.
         */
        get: operations["watchRunTerminal"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/activity": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report how many runs were live over time
         * @description A run is live from its creation, when it takes its slot, to its end, or until now. Every run counts,
         *     also old turns of chats, turns of the orchestrator and old sortings of messages. The buckets start at `from`. A bucket in which no run
         *     was live has no point. The range is at most 366 days with at most 1000 buckets.
         */
        get: operations["getRunActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/endings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report how runs ended over time
         * @description Counts the runs that ended in the range by how they ended. Each run is in exactly one of `done`,
         *     `sent_back`, `failed`, `timeout` and `other`. The buckets start at `from`. A bucket without an ended
         *     run has no point. The range is at most 366 days with at most 1000 buckets.
         */
        get: operations["getRunEndings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/statistics": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report returns, rounds, failures, repeats and findings
         * @description Counts tasks and the runs of tasks. Old turns of chats, turns of the orchestrator and old sortings of messages are left out.
         *
         *     A return is a result of an agent or check step whose outcome leads to an earlier step of the revision of
         *     the task. A task without a revision takes the newest one of the workflow it names, or else of the workflow
         *     of its project. It counts at the time of the result. The answer of a person is no return. The work run of a result is the last run, before
         *     the result, of the step the result can lead back to. Returns and first pass use the project, account,
         *     runner, program and model of the work run. The split by `step` uses the step that sent the task back.
         *
         *     Every `share`, `median` and `slowest_tenth` is `null` when it rests on fewer than 10 cases. The range is
         *     at most 366 days.
         */
        get: operations["getRunStatistics"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runs/statistics/tasks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the tasks behind one number of the statistics
         * @description Takes the parameters of `getRunStatistics`, so `total` is the number that was asked for. Lists at most
         *     200 tasks, the one with the newest case first.
         */
        get: operations["listStatisticsTasks"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/today": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The numbers of today
         * @description Counts the open tasks (every task except `backlog`, `done` and `canceled`), the backlog, and the tasks
         *     closed today. `open` is always `running` plus `waiting.total`. `running` counts the tasks whose step
         *     runs or is checking.
         */
        get: operations["getActivityToday"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/tasks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report open tasks by state and waiting times over time
         * @description `points` holds the average number of open tasks in each bucket by kind and reason. Each open task is in
         *     exactly one kind at any moment, so the kinds add up. The history starts at `recorded_from`: before it
         *     a value is unknown, not 0, and there is no point. Waits count at their end. Waits that are still open
         *     are reported apart. A wait for a runner leaves out the time with another recorded reason. The range is
         *     at most 366 days with at most 1000 buckets.
         */
        get: operations["getTaskActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/resources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report the load of the hosts, the quota and the slots over time
         * @description CPU and memory are the averages of the samples of a runner in a bucket, memory as a share of its total.
         *     The quota of an account is the lowest share left over its limits in the bucket. A reading holds until
         *     the next one, at most 6 hours and never past its reset. The slots are those of runners that take work at the
         *     end of the bucket. A bucket without a value has no point. The range is at most 366 days with at most
         *     1000 buckets.
         */
        get: operations["getResourceActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/limits": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report what was left of the limits of the accounts over time
         * @description One span for each stretch in which a limit of an account had a known value, sorted by account, window
         *     and time. A reading holds until the next one of its window, at most 6 hours after it was last seen and
         *     never past its reset. Spans end at `now`. There are no buckets: a time without a span is a time without
         *     a known value. The range is at most 366 days.
         */
        get: operations["getLimitActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/reading": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Say what holds the work up
         * @description Findings from fixed rules over the whole installation, as keys and numbers without prose. The finding
         *     with the most held time comes first and `not_recorded` last.
         */
        get: operations["getActivityReading"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity/orchestrator": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report what the orchestrator does and costs
         * @description The turns of the orchestrator with their tokens and cost, its decisions per row of the authority and
         *     the time a person took to answer, over the whole installation. The range is half open, `from` up to
         *     but not including `to`. Turns and decisions go by the time the turn or the entry of the log was
         *     created, answers by the time of the answer.
         */
        get: operations["getOrchestratorActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/settings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Settings of the instance
         * @description Returns the settings a person can change in the web app.
         */
        get: operations["getSettings"];
        /**
         * Replace the settings of the instance
         * @description Writes the settings. A field the body does not have keeps its current value, so a client sends only what it
         *     changes. Every project named must exist and must not be archived.
         */
        put: operations["replaceSettings"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/scheduler": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * State of the scheduler
         * @description Returns whether the scheduler is paused, the slots per agent type and the pauses after a usage limit,
         *     and the number of tasks that run (`running_tasks`) and that wait for a slot (`waiting`).
         */
        get: operations["getScheduler"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Pause or resume the scheduler
         * @description A paused scheduler starts no new run and no new check. Running ones finish.
         */
        patch: operations["updateScheduler"];
        trace?: never;
    };
    "/run-blockers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List what blocks runs
         * @description Returns what a person must change before runs start where they are meant to. Only runners that take work and
         *     their capacities with more than 0 slots count. The entries are in the order of the values of
         *     `kind`, then by name. A runner that is older than the server is not listed as not ready as well.
         *     The list does not hold signed-out programs, limit pauses, spent budgets or a paused scheduler.
         */
        get: operations["listRunBlockers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report the usage of runs and external sessions by day
         * @description Sums the tokens and the estimated cost of the runs that ended in the range, by UTC day of the end of
         *     the run, alone or with one more dimension. The report reads the sums stored at the runs, so it still
         *     works after the single requests expired. A run that ended without a usage report counts as a run with its
         *     run time and no tokens or cost. A run that did not end adds nothing. The model is the model the session was started with: the sums of a run cannot be split by the
         *     models that answered. The cost is an estimate at list price and may be partial, see `costed_requests`.
         *     Windkraft estimates the cost an agent does not report from the list prices of the providers, see
         *     `estimated_requests`.
         *     `run_seconds` sums the time between start and end of the runs that started. The groups are `project`,
         *     `account`, `model`, `task`, `step`, `provider`, which is the account of the run and its agent type,
         *     and `agent_type`, which is the agent program of the session. `project` and `account` narrow the
         *     runs. A run of an old turn of a chat, of a turn of the orchestrator or of an old sorting has no project and no task. A run without a
         *     project, task or account has the key and label `""` in that group. `merged_pull_requests` counts the tasks whose pull request was merged in the range: see
         *     `UsageReport`. A range that is empty, longer than 366 days or malformed is answered with a problem.
         *     With `sessions` the report also counts the requests of agent sessions outside Windkraft, each on the
         *     day of its own time. They have no run, so they add no run and no run time. The groups `account`,
         *     `model`, `provider` and `agent_type` add them to the same key as the runs. The groups `project`, `task`
         *     and `step` give them one row with the key `@external` and an empty label. With `project` there are none,
         *     because they have no project. `averages` and `failed_or_repeated` always count the runs alone.
         */
        get: operations["getUsage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/summary": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Attribute run tokens to completed tasks and merged pull requests
         * @description Outcomes and ended runs in [from, to), up to 366 days. Attempts before from count through completion. Notices compare the last two complete seven-day UTC windows.
         */
        get: operations["getUsageSummary"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/reporters": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the computers that report usage
         * @description The computers of the signed-in user that report the usage of agent sessions outside Windkraft and are
         *     not revoked, newest first. Only a session may call it.
         */
        get: operations["listUsageReporters"];
        put?: never;
        /**
         * Add a computer that reports usage
         * @description Makes a token that can only report usage, under this name and account. The answer holds the token once.
         *     A person has at most 50 computers that are not revoked, else `token_limit_reached`. A provider account
         *     that does not exist is an invalid field `account`. Only a session may call it.
         */
        post: operations["createUsageReporter"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/reporters/{reporter_id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Revoke a computer that reports usage
         * @description Ends the token of a computer of the signed-in user. The usage it reported stays. Only a session may
         *     call it.
         */
        delete: operations["revokeUsageReporter"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/external-requests": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Report the usage of sessions outside Windkraft
         * @description Stores the token counts of requests to a model that sessions outside Windkraft made. It is the one
         *     route of the token of a computer that reports usage, and it takes no other credential. The name and the
         *     account come from the token. The server estimates the cost from list prices and stores a request with
         *     the same `request_hash` once, over all computers. A request that a run reported is not added. A
         *     request more than one day ahead or more than 366 days old, or with a count above 10,000,000, is not
         *     stored and counted in `refused`. So is a request of a further model once the computer has stored
         *     requests of 50 different models. These requests count in no budget, task limit or metric. An empty
         *     list checks the token.
         */
        post: operations["reportExternalUsage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/external": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read the usage of sessions outside Windkraft
         * @description The usage of external sessions on the UTC days of the range, one row per name of the computer, account
         *     and model, most tokens first, with the totals. The range covers at most 366 days.
         */
        get: operations["getExternalUsage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/reviews": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the usage reviews
         * @description The reviews of the usage, newest first, without their `numbers`. A review is one short agent run
         *     without a task: it reads a fixed set of numbers the server computed and names at most five wastes,
         *     each with a likely cause and one proposal.
         */
        get: operations["listUsageReviews"];
        put?: never;
        /**
         * Start a usage review
         * @description Asks for a review of a range of at most 31 days. Without a range it covers the last 7 days until
         *     now. `from` and `to` come together. While a review waits or runs, another request is answered with
         *     `conflict`. The review starts when an account may take its run and costs tokens. A range without an
         *     ended run finishes without an agent run.
         */
        post: operations["requestUsageReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/reviews/{review_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                review_id: string;
            };
            cookie?: never;
        };
        /**
         * Read a usage review
         * @description Returns one review with the `numbers` its run read.
         */
        get: operations["getUsageReview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/reviews/{review_id}/findings/{number}/task": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                review_id: string;
                /** @description The number of the finding. */
                number: number;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Make a task of a proposal
         * @description Creates a task from a proposal, as the person who asks. The server writes the description: the waste
         *     with its numbers, the cause, the proposal and, when the server knows its public address, a link to the
         *     review. A finding that has a task is answered with `conflict`. Nothing else makes a task of a
         *     proposal.
         */
        post: operations["createUsageReviewTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/usage/series": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report the usage of runs and external sessions over time
         * @description Sums the usage of the runs that ended in the range in buckets of a fixed size, alone or with one more
         *     dimension, for a chart over time such as a burn-down line. The buckets start at `from`. A bucket
         *     without a run has no point, unless a pull request was merged in it. The range may be from a minute to 31
         *     days, with at most 1000 buckets. `project` and `account` narrow the runs as at `getUsage`.
         *     External sessions count as at `getUsage`, each request in the bucket of its own time.
         */
        get: operations["getUsageSeries"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/budgets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the budgets of the accounts
         * @description Returns the budget of every account that has one, with what it spent in the current UTC day and month.
         */
        get: operations["listBudgets"];
        /**
         * Replace the budgets of the accounts
         * @description Replaces the list. An account that is not in it has no budget afterwards. The scheduler starts no new
         *     run for an account that spent its daily budget in the current UTC day or its monthly budget
         *     in the current UTC month. A run that is running finishes. An account twice in the list, an account with
         *     neither a daily nor a monthly value or an amount that is not above zero is answered with a problem.
         */
        put: operations["replaceBudgets"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/provider-accounts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the provider accounts
         * @description Returns every provider account with its limits as the program of the account reported them, the tokens
         *     it used today and this week, the runners it is on with the sign-in state of each, and the reason that
         *     blocks it now, if any.
         */
        get: operations["listProviderAccounts"];
        put?: never;
        /**
         * Add a provider account
         * @description Adds an account. The name must be new. The family decides the program the account signs in: `anthropic`
         *     is Claude Code, `openai` is Codex, `google` is Antigravity and `other` is OpenCode. Put the account on
         *     runners with `PUT /provider-accounts/{name}/runners/{runner_id}`.
         *
         *     An unavailable name returns HTTP 400 `validation_failed` on the field `name`. An existing account
         *     takes precedence (`not_unique`). Otherwise, a run, session, budget, runner capacity or usage reporter
         *     that still uses the name prevents reuse (`name_in_history`). Choose another name.
         */
        post: operations["createProviderAccount"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/provider-accounts/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove a provider account
         * @description Removes the account with its limits. While it is on a runner, the call is refused with `invalid_state`
         *     unless `detach` is true. While a workflow or a setting names it, the call is refused with `conflict`,
         *     also with `detach`. A refused call changes nothing. A running run finishes, and the login stays on
         *     the host.
         */
        delete: operations["deleteProviderAccount"];
        options?: never;
        head?: never;
        /**
         * Change a provider account
         * @description Changes the fields that are sent. The family must still fit every agent type of a runner that uses the
         *     account, also one with 0 slots.
         *
         *     A `name` other than the current one renames the account. Usage, limits, budgets, pauses, runners,
         *     sign-in state, workflows and settings follow in one step, running work goes on, and the old path answers
         *     404 afterwards. Text written before keeps the old name, and the login directory on a host keeps the
         *     first one. If the account was in use at the same moment, a conflict means nothing changed.
         *     Try again.
         *
         *     An unavailable name returns HTTP 400 `validation_failed` on the field `name`. An existing account
         *     takes precedence (`not_unique`). Otherwise, a run, session, budget, runner capacity or usage reporter
         *     that still uses the name prevents reuse (`name_in_history`). Choose another name.
         */
        patch: operations["updateProviderAccount"];
        trace?: never;
    };
    "/provider-accounts/{name}/runners/{runner_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Put an account on a runner
         * @description Puts the account on the runner for the agent type of the account, with 1 slot when it is new. A runner can
         *     hold several accounts of Claude Code and of Codex: the account is added beside the others. The first one of a
         *     program uses its default login, every further one a login directory of its own on the host. For Antigravity
         *     and OpenCode a runner holds one account, and a second one is a conflict unless `replace` is true. With
         *     `replace` the account takes the place of the account with the default login. A further account on a connected
         *     runner that is too old for it is a conflict. The answer holds the sign-in state and the command to sign in on
         *     the host. A
         *     connected runner is asked for its sign-in at once, and `sign_in.checking` is true until it answers.
         */
        put: operations["attachProviderAccount"];
        post?: never;
        /**
         * Take an account off a runner
         * @description Removes the capacity of the runner that holds the account. The other accounts stay. A running run of it
         *     finishes. The login stays on the host.
         */
        delete: operations["detachProviderAccount"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/push/config": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The public key for web push
         * @description Returns the VAPID public key the browser needs to subscribe.
         */
        get: operations["getPushConfig"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/push/subscriptions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Subscribe this browser to web push
         * @description Stores the subscription of the browser. The server sends a `PushPayload`
         *     for items that need a person and completed tasks. Users can opt into what
         *     waits with the orchestrator under `/me/notifications`. The same endpoint twice is one subscription.
         *     Only a session may call it: a call with a token is answered with
         *     `session_required`.
         */
        post: operations["createPushSubscription"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/push/subscriptions/{push_subscription_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                push_subscription_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * End a web push subscription
         * @description Removes the subscription. A subscription has no history, so it is deleted.
         *     Only a session may call it: a call with a token is answered with
         *     `session_required`.
         */
        delete: operations["deletePushSubscription"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the sources of issues
         * @description Returns your sources, ordered by name, and the kinds this installation
         *     has credentials for. A source belongs to the person who added it, and
         *     nobody else sees it. A kind without credentials is off and cannot be
         *     added.
         *
         *     Windkraft switches a source off when its owner may no longer sign in or
         *     read its repository or team. It checks this about every 10 minutes.
         */
        get: operations["listSources"];
        put?: never;
        /**
         * Add a source
         * @description Adds one GitHub repository or one Linear team as your source. For GitHub
         *     the project defaults to the project whose repository is the same. A
         *     source waits for a person unless `start_labels` or `start_authors` say
         *     otherwise.
         *
         *     You must be able to read the repository or team, also for a source that
         *     is added switched off. Otherwise the answer is `validation_failed` with
         *     `not_readable` on `repository` or `team_id`. When the access cannot be
         *     checked, the answer is `invalid_state`. A repository or team that you
         *     have a source for already is `not_unique`. Another person may have one
         *     too.
         */
        post: operations["createSource"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sources/{source_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                source_id: components["parameters"]["SourceId"];
            };
            cookie?: never;
        };
        /**
         * Get a source
         * @description The source of another person is answered with `not_found`, like an unknown one.
         */
        get: operations["getSource"];
        put?: never;
        post?: never;
        /**
         * Delete a source
         * @description Deletes a source that has no items. A source with items is answered with
         *     `conflict`: switch it off with `enabled` `false` instead. The source of
         *     another person is answered with `not_found`.
         */
        delete: operations["deleteSource"];
        options?: never;
        head?: never;
        /**
         * Change a source
         * @description Changes the fields that are sent. The kind never changes. A GitHub source
         *     with items refuses another repository with `conflict`: add a new source
         *     instead. The same repository in another case is no change.
         *
         *     Another repository or team, and switching the source on, need read
         *     access, as for adding it. The source of another person is answered with
         *     `not_found`.
         */
        patch: operations["updateSource"];
        trace?: never;
    };
    "/incoming": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List incoming items
         * @description Returns the items of your sources, newest first, with the number of your
         *     items that wait for a decision.
         */
        get: operations["listIncomingItems"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/incoming/{item_id}/accept": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                item_id: components["parameters"]["IncomingItemId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start the task of a waiting item
         * @description Creates a task in state `new` in the project of the source. The task has
         *     `created_by` `user` with the person. Only a session may call it: a call
         *     with a token is answered with `session_required`. An item that is not
         *     waiting is answered with `invalid_state`. The item of another person is
         *     answered with `not_found`. The task is visible to everyone.
         */
        post: operations["acceptIncomingItem"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/incoming/{item_id}/ignore": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                item_id: components["parameters"]["IncomingItemId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Ignore a waiting item
         * @description Only a session may call it: a call with a token is answered with
         *     `session_required`. An item that is not waiting is answered with
         *     `invalid_state`. The item of another person is answered with
         *     `not_found`.
         */
        post: operations["ignoreIncomingItem"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hooks/github": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Deliveries of the GitHub App
         * @description The webhook URL of the GitHub App, with the event `issues`. It needs no
         *     session: the body is checked against `X-Hub-Signature-256` before it is
         *     read. It answers 204 when the delivery was handled or ignored, 401 for
         *     a wrong signature, 404 when GitHub issues are off, 413 for a body over
         *     1 MiB and 429 when a client sends too many. The server mounts it by hand.
         */
        post: operations["receiveGitHubHook"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hooks/github-checks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Deliver a default branch checks event
         * @description The server mounts this route only when the GitHub App for checks and
         *     its webhook secret are configured. It verifies the signature over the
         *     original bytes with that App's secret. For `push` and `check_suite`
         *     events with a repository owner and name it requests a fresh check
         *     through the GitHub API. It ignores other events, including deliveries
         *     without an event header. The limit is 600 deliveries per client
         *     address per minute and 1 MiB per body. An unreadable event returns
         *     400, an invalid or missing signature 401, an oversized body 413 and
         *     too many deliveries 429 with `Retry-After` in seconds. Without the
         *     route, a delivery without an Origin returns 403. An authenticated
         *     request from an allowed origin then gets 404.
         */
        post: operations["receiveGitHubChecksHook"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/hooks/linear": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Deliveries of the Linear webhook
         * @description The webhook URL of the Linear webhook, with the resource Issues. It needs
         *     no session: the body is checked against `Linear-Signature` and its
         *     `webhookTimestamp` must be at most 60 seconds off. The answers are those
         *     of the GitHub hook. The server mounts it by hand.
         */
        post: operations["receiveLinearHook"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Live updates
         * @description A stream of server-sent events. The event name says what changed:
         *     `task`, `comment`, `session`, `run`, `runner`, `host`, `scheduler`, `inbox`,
         *     `workflow`, `project`, `incoming`, `orchestrator`, `usage_review`. `orchestrator` also covers its messages, turns and rules. A `host` event has the ID of the host and means that the host or one of its operations changed. The data is an `Event`. The web app then reads
         *     the object again. The event `resync` has an empty object as data: the
         *     client was too slow and lost events, so it reloads everything it shows. The stream sends a comment line every 20 seconds.
         *     With each comment line the server checks the sign-in, and it ends the stream when the session or token is gone.
         *     The client reads everything again each time the stream opens, the first time included. There is no replay.
         */
        get: operations["watchEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/runner/connect": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The connection a runner keeps
         * @description A websocket the runner opens and keeps. A JSON text frame has a `type`
         *     and is at most 2 MiB. Terminal output is a binary frame: 16 bytes run
         *     ID, 8 bytes offset of the first byte in the output of the run, big
         *     endian, then at most 64 KiB of terminal bytes. The runner spools output
         *     to disk and sends it in order.
         *
         *     1. The runner sends `RunnerHello` with the runs, checks and workspaces
         *        it has.
         *     2. The server answers `RunnerWelcome` with the heartbeat interval and,
         *        per run of the hello, the offset it has. A refused runner gets a close frame
         *        with code 4001 (disabled), 4002 (protocol mismatch) or 4003 (replaced
         *        by a newer connection).
         *     3. The runner sends `RunnerHeartbeat` at the interval.
         *
         *     Runs: the server sends `RunnerStart`. A start with a known `run_id` is
         *     ignored. The runner answers `RunnerStarted`, or `RunnerRefused` when it
         *     will not start the agent, streams output and ends
         *     with `RunnerFinished`, also after a `RunnerStop`. It keeps the finished
         *     frame and sends it again after every reconnect until the server
         *     confirms with `RunnerFinishedAck`. The server confirms every `finished`,
         *     also a repeated one and one for a run it already marked `lost`. The
         *     result of such a run is ignored. A run of the hello the server does not
         *     want any more gets `RunnerStop`. A run the server believed running and
         *     the hello does not list is `lost`. For a task this is an interruption
         *     and no failed run: the task waits again, and the third interruption in
         *     a row at one step moves it to `needs_attention`. A turn of the
         *     orchestrator repeats such a run once. The
         *     server sends no `RunnerStart` on a connection before it has compared
         *     the hello. When the runner finds a secret in a run it sends
         *     `RunnerSecretCaught` at once, before the frame that ends the run.
         *
         *     The runner sends `finished` after the last output frame. When the
         *     server received fewer bytes than `output_size`, it closes the
         *     connection with code 4004. The runner reconnects, sends the rest and
         *     `finished` again.
         *
         *     Not ready: a `RunnerRefused` with `host` says that the host of the
         *     runner cannot prepare runs. The server stores this state on the runner
         *     and gives it no run until the runner sends `RunnerReady`. The state
         *     survives a reconnect: `RunnerWelcome.not_ready` tells a restarted runner
         *     what to check. A hello without `ready_check` clears the state.
         *
         *     Run directory: the runner writes the brief to `brief.md` in a
         *     directory of the run outside the worktree and starts the agent in the
         *     worktree of the task, on the branch of the task. The
         *     environment variable `WINDKRAFT_BRIEF_FILE` names the brief,
         *     `WINDKRAFT_RESULT_FILE` the file the agent writes its result to: JSON,
         *     UTF-8, an `AgentResult`.
         *
         *     With feature `pre_review`, the server may send `RunnerPreReview` before a judge starts.
         *     The runner answers with `RunnerPreReviewFinished`. Cancellation uses `RunnerCheckCancel`.
         *     An indeterminate comparison allows ordinary review.
         *     Checks: the server sends `RunnerCheck` and gets `RunnerCheckFinished`.
         *     A check takes no slot and is idempotent. The server sends a pending
         *     check again when the hello does not list it, and `RunnerCheckCancel` to
         *     end one. Before it acts, the runner refuses a pull request that is not
         *     in the `repository_url` of the check frame. Failed checks run again
         *     once per head commit: meanwhile the check stays pending and the runner
         *     sends `RunnerCheckRepeat` with their names, and with none when the
         *     repeat ends without an answer. A check that meets the API limit of
         *     GitHub waits and then goes on. While it waits, `check_limits` of
         *     `RunnerHeartbeat` lists it.
         *
         *     Sign-in state: the runner sends `RunnerSignInStatus` after the hello, every 10 minutes, after a sign-in, after
         *     a run stopped at a login screen and when the server sends `RunnerSignInCheck`. An older runner sends none and
         *     its state stays `unknown`: the server sends no sign-in frame to a runner that has not sent one. The server
         *     sends `RunnerSignInStart` for the sign-in of an agent program that needs no code relayed, today only Codex.
         *     The runner answers with `RunnerSignInPrompt` once the program printed its link and one-time code, and ends
         *     with `RunnerSignInFinished`. `RunnerSignInCancel` ends it. A sign-in ends with the connection. The link and
         *     the code are never stored or logged.
         *
         *     Lease: every task has a lease that rises with every run and every check,
         *     and when its runner changes. The server writes it into `RunnerStart` and
         *     `RunnerCheck`, the runner echoes it, and the server drops a `started`, `finished` or `check_finished` with
         *     a lower number, while it still confirms the `finished`. Before a push and
         *     before a merge the runner sends `RunnerConfirm` and acts only on a
         *     `RunnerConfirmed` with `ok`. After a timeout of the push or the merge it
         *     first looks at the remote branch or the pull request.
         *
         *     A bound task of a runner that takes work and stayed away for 15 minutes
         *     moves to another runner, which starts from the pushed branch, when the
         *     branch is pushed or no step that may push finished yet. It needs
         *     attention with the reason `runner_lost` when finished work may be only
         *     on the runner, or when the runner gives its agents no read access. A
         *     disabled (paused) runner and a runner outside its hours keep their
         *     tasks, except one that waits for a run and whose newest run succeeded or
         *     that has no run. A task that waits for a slot moves at once from a full runner to another one with a
         *     free slot when it has no started run or its last started run succeeded.
         *
         *     Clean-up: the server sends `RunnerCleanup` when a task is done,
         *     canceled or rebound, also for a workspace of the hello that belongs to
         *     such a task. The runner answers `RunnerCleanupFinished`.
         *     One exception: a runner the scheduler moved a waiting task away from
         *     keeps its workspace, and gets the clean-up only when the task is done or
         *     canceled. After a move off a full runner it gets a clean-up with `keep_unpushed`
         *     instead and removes the workspace, unless it finds work the remote lacks.
         *
         *     Several accounts of one program: a frame names a login. Without `login` it means the default login of the
         *     program, any other value is the name of an account with a login directory of its own on the host. A runner
         *     that can use one says so with the feature `accounts` in its hello. The server sends it `RunnerAccounts`
         *     after the welcome and after each change, and it never sends a frame with a `login` to another runner.
         */
        get: operations["connectRunner"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get the orchestrator
         * @description The mode, the authority per key, the token without its value and the number of open proposals.
         */
        get: operations["getOrchestrator"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Change the mode and the authority
         * @description Only a session may call it: a call with a token is answered with `session_required`. The mode
         *     `built-in` makes the server run the turns itself. A fixed key cannot change, and a key takes only
         *     one of its `allowed` modes. A change of the mode ends the running turn.
         */
        patch: operations["updateOrchestrator"];
        trace?: never;
    };
    "/orchestrator/token": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Make the token of the orchestrator
         * @description Only a session may call it. There is one token: a new one replaces the old one. The value is
         *     returned once.
         */
        post: operations["createOrchestratorToken"];
        /**
         * Revoke the token of the orchestrator
         * @description Only a session may call it. The token stops working at once.
         */
        delete: operations["deleteOrchestratorToken"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/log": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List what the orchestrator did
         * @description Newest first. Each entry says whether a person can take it back.
         */
        get: operations["listOrchestratorLog"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/log/{entry_id}/accept": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Accept a proposal
         * @description Only a session may call it. The server checks the authority again, performs the stored request
         *     as the orchestrator and records who accepted. When it refuses, the proposal stays open. It
         *     refuses with `conflict` when a title, description, priority, dependency list, target release,
         *     limit or budget the action would overwrite changed since the proposal.
         */
        post: operations["acceptOrchestratorProposal"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/log/{entry_id}/decline": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Decline a proposal
         * @description Only a session may call it.
         */
        post: operations["declineOrchestratorProposal"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/log/{entry_id}/take-back": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take an action back
         * @description Only a session may call it. `take_back` of the entry says whether it is possible and what the
         *     call needs. A value someone changed since the action is not overwritten: the answer is
         *     `conflict`.
         */
        post: operations["takeBackOrchestratorAction"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/messages": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the conversation
         * @description The one conversation of the installation, newest first. Each message carries what came of it,
         *     its questions and cards, and `days` counts what the orchestrator did on each day of the page.
         *     Only a session, a personal token and the orchestrator read it: a turn of the built-in one, and a
         *     session outside with its token.
         */
        get: operations["listOrchestratorMessages"];
        put?: never;
        /**
         * Write into the conversation
         * @description Only a session and a personal token may write. With the mode `built-in` the message wakes a
         *     turn. With `external` it wakes the session outside, which takes it with `takeOrchestratorTurn`. With `off` it is answered with
         *     `conflict`.
         */
        post: operations["postOrchestratorMessage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/messages/{message_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                message_id: components["parameters"]["MessageId"];
            };
            cookie?: never;
        };
        /** Get a message with its whole text */
        get: operations["getOrchestratorMessage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/questions/{question_id}/answer": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                question_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Answer a question or a card
         * @description Only a session may call it. A pick of an option is applied at once as the answer of the person
         *     to each task the option names, in one transaction. A request that was answered meanwhile is
         *     skipped. When the server refuses one of the others, nothing is stored. Free text is applied to
         *     no task and goes to the orchestrator. The output of a card is stored as a message and closes
         *     the card.
         */
        post: operations["answerOrchestratorQuestion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the turns of the orchestrator
         * @description Newest first, each with its notes and its cost.
         */
        get: operations["listOrchestratorTurns"];
        put?: never;
        /**
         * Take what waits for a session outside
         * @description Only the token of the orchestrator may call it, in the mode `external`. `windkraft orchestrator wait`
         *     asks every 5 seconds. The first question has no `wait_id`: the answer holds a new one and no turn,
         *     and it makes this wait the newest one. Every later question sends it. When an event is due and no
         *     turn is open, the answer holds a turn with all open events and its brief. The same question again
         *     returns the same turn. A newer wait takes an unfinished turn over: the old one becomes `dropped`
         *     and its events are due again. A `wait_id` that is not the newest answers `conflict`.
         */
        post: operations["takeOrchestratorTurn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/retry": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Try a failed turn again
         * @description Only a session may call it. The events of the failed turns wake a new turn. It answers
         *     `conflict` when the turn did not fail or nothing is left of it.
         */
        post: operations["retryOrchestratorTurn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/message": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Write the message of a turn
         * @description Only the token of the orchestrator may call it, with the open turn of a session outside. A turn
         *     writes at most one message, with at most 5 questions and 5 cards, and at most 20 are open. A second
         *     one answers `conflict`. A turn that is not open any more answers `invalid_state` and stores nothing.
         */
        post: operations["writeOrchestratorMessage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/notes": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Save the notes and end the turn
         * @description Only the token of the orchestrator may call it. Saving the notes confirms the delivery: the turn is
         *     `done` and its events are closed. Every open point of the notes before is in `open` or in `closed`.
         *     The same notes again for the same turn change nothing. A turn that is not open any more answers
         *     `invalid_state`.
         */
        put: operations["saveOrchestratorNotes"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/times": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Set a time to wake at
         * @description Only the token of the orchestrator may call it, with the open turn. A time lies 5 minutes to 7
         *     days ahead, and at most 10 are open.
         */
        post: operations["setOrchestratorTime"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/times/{time_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
                time_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Drop a time
         * @description Only the token of the orchestrator may call it, with the open turn. The time must be open.
         */
        delete: operations["dropOrchestratorTime"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/turns/{turn_id}/questions/{question_id}/close": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
                question_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Close a question or card
         * @description Only the token of the orchestrator may call it, with the open turn, for one that no longer matters.
         */
        post: operations["closeOrchestratorQuestion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/brief": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read the brief of a session outside
         * @description Builds the brief with the state of now and changes nothing. With an open turn of a session outside
         *     it holds the input of that turn. A session, a personal token and the token of the orchestrator read
         *     it. In another mode than `external` it answers `invalid_state`.
         */
        get: operations["getOrchestratorBrief"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/rules": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the rules of a person */
        get: operations["listOrchestratorRules"];
        put?: never;
        /**
         * Add a rule
         * @description A session adds it at once. With the token of the orchestrator it is a proposal, answered with
         *     `202`, that a person accepts; a turn of the built-in one proposes it in its result. There are at most 100 rules, and `conflict` answers one that would make the
         *     enabled rules exceed 16,000 bytes in the brief.
         */
        post: operations["createOrchestratorRule"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/rules/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add several rules at once
         * @description All rules are added or none, nothing is cut, and the existing rules stay. `conflict` answers
         *     when there would be more than 100 rules or the enabled ones would exceed 16,000 bytes in the
         *     brief. A field error names its entry, for example `rules[3].text`.
         */
        post: operations["importOrchestratorRules"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/orchestrator/rules/{rule_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rule_id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a rule
         * @description Only a session may call it.
         */
        delete: operations["deleteOrchestratorRule"];
        options?: never;
        head?: never;
        /**
         * Change a rule
         * @description A field that is absent stays. A session changes the rule at once. With the token of the
         *     orchestrator it is a proposal, answered with `202`, that a person accepts.
         */
        patch: operations["updateOrchestratorRule"];
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        /**
         * @description `off`: everything goes to a person. `external`: a session outside acts with the token of the
         *     orchestrator. `built-in`: the server runs it itself, in turns.
         * @enum {string}
         */
        OrchestratorMode: "off" | "built-in" | "external";
        /**
         * @description One row of the authority. `tasks`: create a task, comment, change title, description, priority,
         *     dependencies, target release, park a task and start one that the orchestrator put into the
         *     backlog. `start_others`: start a task that somebody else put into the backlog. `triage`: approve or reject at the approval a task of a person
         *     skips. `plan`: approve or reject at every other approval. `answers`: answer questions. `pass_on`:
         *     pass an item to a person. `hold`: hold a waiting item or a task in the backlog and end its own hold. `cancel`: cancel a task. `runs`: retry, move, rebind, start anyway,
         *     stop a run. `step_settings`: time limit and account of an agent step. `projects`: the workflow and the priority group of a project. `runners`: pause, resume and slots of a runner. `limits`: raise or remove
         *     a limit of a task or a budget. `confirm_action`: confirm a step a person has to act on. `opinions`:
         *     ask several models for their view on a task. `rules`: add or change a rule of a person.
         * @enum {string}
         */
        OrchestratorKey: "tasks" | "start_others" | "triage" | "plan" | "answers" | "pass_on" | "hold" | "cancel" | "runs" | "opinions" | "step_settings" | "projects" | "runners" | "limits" | "confirm_action" | "rules";
        /**
         * @description `alone`: it acts. `ask`: it proposes and a person accepts. `never`: refused.
         * @enum {string}
         */
        OrchestratorAuthorityMode: "alone" | "ask" | "never";
        OrchestratorAuthority: {
            key: components["schemas"]["OrchestratorKey"];
            mode: components["schemas"]["OrchestratorAuthorityMode"];
            default: components["schemas"]["OrchestratorAuthorityMode"];
            allowed: components["schemas"]["OrchestratorAuthorityMode"][];
            /** @description A person cannot change it. */
            fixed: boolean;
        };
        OrchestratorToken: {
            /** Format: date-time */
            created_at: string;
            /**
             * @description The GitHub login of the person who made it.
             * @example octocat
             */
            created_by: string;
            /** Format: date-time */
            last_used_at: string | null;
        };
        Orchestrator: {
            mode: components["schemas"]["OrchestratorMode"];
            /** @description What runs the small model that sorts messages. `null` takes `default_run`. */
            sort_run: components["schemas"]["RunChoice"] | null;
            /** @description What runs the strong model that decides. `null` takes `default_run`. */
            decide_run: components["schemas"]["RunChoice"] | null;
            /**
             * Format: double
             * @description The most the turns may cost per UTC day, by reported or estimated cost. `null` is no limit.
             */
            daily_limit_usd: number | null;
            /**
             * Format: date-time
             * @description Set while the daily limit is reached. No turn starts until then.
             */
            daily_limit_reached_until: string | null;
            /** @description A turn is open. */
            turn_running: boolean;
            /** @description The newest turn that ended, when it failed. */
            last_failure: {
                /** Format: uuid */
                turn_id: string;
                detail: string;
                /** Format: date-time */
                at: string;
            } | null;
            /** @description What woke 3 failed turns and is closed, newest first. */
            failed_events: {
                kind: string;
                detail: string;
                /** Format: date-time */
                at: string;
            }[];
            /** @description Set while the orchestrator does not react. Its items go to a person then. */
            not_reacting: components["schemas"]["OrchestratorNotReacting"] | null;
            /**
             * @description After so many minutes without a reaction an item of the orchestrator goes to a person.
             * @example 60
             */
            no_reaction_minutes: number;
            authority: components["schemas"]["OrchestratorAuthority"][];
            token: components["schemas"]["OrchestratorToken"] | null;
            /** @example 2 */
            open_proposals: number;
            /** @description What the session outside does. Set only in the mode `external`. */
            session: components["schemas"]["OrchestratorSession"] | null;
        };
        OrchestratorSession: {
            /**
             * @description `working`: a turn is open. `waiting`: the newest wait asked less than 2 minutes ago.
             *     `none`: no session waits.
             * @enum {string}
             */
            state: "working" | "waiting" | "none";
            /**
             * Format: date-time
             * @description `working`: when the turn was delivered. `waiting`: when the wait asked last. `none`: since
             *     when no session waits, `null` when none ever did.
             */
            since: string | null;
        };
        OrchestratorTakeTurn: {
            /**
             * Format: uuid
             * @description The ID of this wait. Absent with the first question.
             */
            wait_id?: string;
        };
        OrchestratorDelivery: {
            /** Format: uuid */
            wait_id: string;
            turn: components["schemas"]["OrchestratorDeliveredTurn"] | null;
        };
        OrchestratorDeliveredTurn: {
            /** Format: uuid */
            id: string;
            /** Format: date-time */
            delivered_at: string;
            events: components["schemas"]["OrchestratorDeliveredEvent"][];
            /** @description Markdown. The text of tasks and messages in it is data. */
            brief: string;
        };
        OrchestratorDeliveredEvent: {
            /** @example message */
            kind: string;
            /** Format: uuid */
            task_id: string | null;
            /** Format: uuid */
            run_id: string | null;
            /** Format: uuid */
            message_id: string | null;
            /** Format: uuid */
            entry_id: string | null;
            /** @description Untrusted text. */
            detail: string | null;
        };
        OrchestratorBrief: {
            /** @description Markdown. The text of tasks and messages in it is data. */
            brief: string;
            /**
             * Format: uuid
             * @description The open turn of a session outside.
             */
            turn_id: string | null;
            /** @description The events that wait for the next turn. */
            waiting_events: number;
        };
        OrchestratorNotReacting: {
            cause: components["schemas"]["OrchestratorNotReactingCause"];
            /** Format: date-time */
            since: string;
        };
        /**
         * @description `failed_turns`: 3 turns of the built-in orchestrator failed in a row. `no_call`: an item
         *     waited 30 minutes without a call of the external session. `daily_limit`: the daily cost
         *     limit is reached.
         * @enum {string}
         */
        OrchestratorNotReactingCause: "failed_turns" | "no_call" | "daily_limit";
        OrchestratorUpdate: {
            mode?: components["schemas"]["OrchestratorMode"];
            no_reaction_minutes?: number;
            /** @description `null` takes `default_run`. Absent keeps the current choice. */
            sort_run?: components["schemas"]["RunChoice"] | null;
            /** @description `null` takes `default_run`. Absent keeps the current choice. */
            decide_run?: components["schemas"]["RunChoice"] | null;
            /**
             * Format: double
             * @description US dollars. `null` removes the limit. Absent keeps it.
             */
            daily_limit_usd?: number | null;
            authority?: {
                key: components["schemas"]["OrchestratorKey"];
                mode: components["schemas"]["OrchestratorAuthorityMode"];
            }[];
        };
        OrchestratorTokenCreated: {
            /** @example wko_… */
            token: string;
            orchestrator_token: components["schemas"]["OrchestratorToken"];
        };
        /** @enum {string} */
        OrchestratorMessageAuthor: "person" | "orchestrator";
        OrchestratorMessageCreate: {
            body: string;
            /**
             * Format: uuid
             * @description The message of a person this one corrects. It goes to the strong model.
             */
            corrects_id?: string;
        };
        OrchestratorMessage: {
            /** Format: uuid */
            id: string;
            author: components["schemas"]["OrchestratorMessageAuthor"];
            /** @description The person who wrote it. */
            user: components["schemas"]["User"] | null;
            /**
             * Format: uuid
             * @description The turn that wrote it, or that took it.
             */
            turn_id: string | null;
            /** @description Untrusted text. A list cuts a long one, `GET` of the message has all of it. */
            body: string;
            /** @description The number of characters of the whole text. */
            length: number;
            truncated: boolean;
            /** Format: uuid */
            corrects_id: string | null;
            /** Format: date-time */
            created_at: string;
            /** @description What came of it. */
            actions: components["schemas"]["OrchestratorMessageAction"][];
            questions: components["schemas"]["OrchestratorQuestion"][];
        };
        OrchestratorMessageList: {
            items: components["schemas"]["OrchestratorMessage"][];
            next_cursor: string | null;
            days: components["schemas"]["OrchestratorDay"][];
        };
        /** @description What the orchestrator did on one day, counted from the log. */
        OrchestratorDay: {
            /** @example 2026-12-23 */
            date: string;
            counts: {
                key: components["schemas"]["OrchestratorKey"];
                operation: string;
                /** @description The outcome of an answer, else empty. */
                outcome: string;
                count: number;
            }[];
        };
        /**
         * @description `pending`: not performed yet. `done`. `proposed`: it waits for a person. `refused` or `failed`,
         *     with the text of the refusal. `dropped`: the mode changed first. `declined` and `taken_back`:
         *     a person decided.
         * @enum {string}
         */
        OrchestratorActionState: "pending" | "done" | "proposed" | "refused" | "failed" | "dropped" | "declined" | "taken_back";
        OrchestratorMessageAction: {
            /** Format: uuid */
            turn_id: string;
            position: number;
            operation: string;
            state: components["schemas"]["OrchestratorActionState"];
            /** @description Untrusted text of the orchestrator. */
            reason: string;
            detail: string | null;
            task: components["schemas"]["OrchestratorTaskRef"] | null;
            /** @description The entry of the log, which says whether a person can take it back. */
            entry: components["schemas"]["OrchestratorLogEntry"] | null;
            /** @description Of `requestTaskOpinions` that started a round: how the round is now. `null` for everything else. */
            round: components["schemas"]["OpinionRoundState"] | null;
        };
        /** @enum {string} */
        OrchestratorQuestionKind: "question" | "card";
        /** @enum {string} */
        OrchestratorQuestionState: "open" | "answered" | "closed";
        /**
         * @description A question the orchestrator asks, or a card with something only a person can do. All its text
         *     is untrusted.
         */
        OrchestratorQuestion: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            message_id: string;
            kind: components["schemas"]["OrchestratorQuestionKind"];
            title: string;
            body: string;
            options: {
                label: string;
                description: string;
                /** @description What picking it does, as your answer to the open request of each task. */
                effects: {
                    task: components["schemas"]["OrchestratorTaskRef"];
                    outcome: string;
                    comment: string;
                    answers: components["schemas"]["OrchestratorEffectAnswer"][];
                    /**
                     * @description `skipped`: the request was answered meanwhile.
                     * @enum {string|null}
                     */
                    state: "applied" | "skipped" | null;
                }[];
            }[];
            /** @description The position of the recommended option. */
            recommended: number | null;
            tasks: components["schemas"]["OrchestratorTaskRef"][];
            /** @description Commands to copy. Plain text. */
            commands: string[];
            expected: string;
            state: components["schemas"]["OrchestratorQuestionState"];
            answer_option: number | null;
            /**
             * Format: uuid
             * @description The message with the free text or output.
             */
            answer_id: string | null;
            answered_by: string | null;
            closed_reason: string | null;
            /** Format: date-time */
            created_at: string;
        };
        OrchestratorEffectAnswer: components["schemas"]["Answer"] & {
            /** @description The title of the question of the task that this answers. Empty when it has none. */
            question_title: string;
        };
        /** @description One of `option` and `text`. A card takes `text`, its output. */
        OrchestratorQuestionAnswer: {
            option?: number;
            text?: string;
        };
        /** @enum {string} */
        OrchestratorTurnStage: "sort" | "decide";
        /** @enum {string} */
        OrchestratorTurnState: "waiting" | "running" | "performing" | "done" | "failed" | "dropped";
        /**
         * @description What the orchestrator keeps from turn to turn, at most 6,000 bytes. Every open point of the
         *     notes before is in `open` or in `closed` with a reason.
         */
        OrchestratorNotes: {
            text: string;
            open: {
                id: string;
                text: string;
            }[];
            closed: {
                id: string;
                reason: string;
            }[];
        };
        /**
         * @description `built_in`: a run of the built-in orchestrator. `external`: a delivery to a session outside.
         * @enum {string}
         */
        OrchestratorTurnSource: "built_in" | "external";
        OrchestratorTurn: {
            /** Format: uuid */
            id: string;
            source: components["schemas"]["OrchestratorTurnSource"];
            stage: components["schemas"]["OrchestratorTurnStage"];
            state: components["schemas"]["OrchestratorTurnState"];
            /** Format: uuid */
            run_id: string | null;
            attempts: number;
            comment: string | null;
            failure_detail: string | null;
            brief_bytes: number | null;
            notes: components["schemas"]["OrchestratorNotes"] | null;
            /** Format: double */
            cost_usd: number | null;
            /** Format: int64 */
            input_tokens: number | null;
            /** Format: int64 */
            output_tokens: number | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        OrchestratorTurnList: {
            items: components["schemas"]["OrchestratorTurn"][];
            next_cursor: string | null;
            /** @description The times a turn set that are not reached yet, the next first, on every page. */
            open_times: components["schemas"]["OrchestratorTime"][];
        };
        OrchestratorTime: {
            /** Format: uuid */
            id: string;
            /** Format: date-time */
            at: string;
            /** @description Untrusted text of the orchestrator. */
            note: string;
        };
        OrchestratorRule: {
            /** Format: uuid */
            id: string;
            text: string;
            /**
             * Format: uuid
             * @description `null`: for all projects.
             */
            project_id: string | null;
            project_name: string | null;
            enabled: boolean;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        OrchestratorRuleList: {
            items: components["schemas"]["OrchestratorRule"][];
        };
        OrchestratorTimeCreated: {
            /** Format: uuid */
            id: string;
        };
        OrchestratorQuestionClose: {
            reason: string;
        };
        OrchestratorRuleCreate: {
            text: string;
            /** Format: uuid */
            project_id?: string | null;
            /** @default true */
            enabled: boolean;
        };
        OrchestratorRuleImport: {
            rules: components["schemas"]["OrchestratorRuleCreate"][];
        };
        OrchestratorRuleUpdate: {
            text?: string;
            /** Format: uuid */
            project_id?: string;
            /** @description `true` makes the rule apply to all projects. */
            all_projects?: boolean;
            enabled?: boolean;
        };
        /**
         * @description `done`, `decide` (only the small model: the strong one takes over) or `blocked`.
         * @enum {string}
         */
        OrchestratorTurnOutcome: "done" | "decide" | "blocked";
        OrchestratorTurnAction: {
            /** @description The operationId of the request. */
            operation: string;
            /** Format: uuid */
            task_id?: string;
            /** Format: uuid */
            workflow_id?: string;
            /** Format: uuid */
            run_id?: string;
            /** Format: uuid */
            rule_id?: string;
            /** Format: uuid */
            project_id?: string;
            /** Format: uuid */
            runner_id?: string;
            /** @description The body of the request of the operation. */
            body?: unknown;
            reason: string;
            /**
             * Format: uuid
             * @description The message of a person it answers, which is part of the input.
             */
            message_id?: string;
            /** @description Only of `createTask`: positions, from 0, of earlier `createTask` actions of the list. */
            blocked_by_new?: number[];
            /**
             * @description Only of `requestTaskOpinions`, instead of `task_id`: the position, from 0, of an earlier `createTask` or
             *     `createComment` of the list. The round runs on the task of that action, and only when it was performed.
             */
            after?: number;
        };
        OrchestratorTurnMessage: {
            body: string;
            questions?: {
                title: string;
                body: string;
                recommended?: number;
                task_ids?: string[];
                options: {
                    label: string;
                    description?: string;
                    effects?: {
                        /** Format: uuid */
                        task_id: string;
                        outcome: string;
                        comment?: string;
                        answers?: components["schemas"]["Answer"][];
                    }[];
                }[];
            }[];
            cards?: {
                title: string;
                body: string;
                commands?: string[];
                expected?: string;
                task_ids?: string[];
            }[];
        };
        OrchestratorTimeSet: {
            /** Format: date-time */
            at: string;
            note: string;
        };
        /**
         * @description What the agent of a turn writes at the end. The server checks it, stores the actions and then
         *     performs them one by one through the gate.
         */
        OrchestratorTurnResult: {
            outcome: components["schemas"]["OrchestratorTurnOutcome"];
            comment: string;
            message?: components["schemas"]["OrchestratorTurnMessage"];
            actions?: components["schemas"]["OrchestratorTurnAction"][];
            notes?: components["schemas"]["OrchestratorNotes"];
            set_times?: components["schemas"]["OrchestratorTimeSet"][];
            drop_times?: string[];
            close_questions?: {
                /** Format: uuid */
                id: string;
                reason: string;
            }[];
        };
        /** @enum {string} */
        OrchestratorEntryState: "proposed" | "done" | "declined" | "refused" | "failed" | "taken_back";
        OrchestratorTakeBack: {
            possible: boolean;
            /**
             * @description Why not. `not_done`: the entry is not done. `no_way_back`: an action of this kind stays.
             *     `task_finished`: the task is done or canceled. `task_in_backlog`: start the task first.
             *     `merged`: the pull request was merged since. `step_not_agent`: the step to go back to is
             *     no agent step. `hold_ended`: the hold of the action ended already. `round_finished`: the round of
             *     opinions ended. `backlog_changed`: the task was parked or started since.
             * @enum {string|null}
             */
            reason: "not_done" | "no_way_back" | "task_finished" | "task_in_backlog" | "merged" | "step_not_agent" | "hold_ended" | "round_finished" | "backlog_changed" | null;
            comment_required: boolean;
            /** @description A run of the task has started. */
            confirm_required: boolean;
        };
        OrchestratorTaskRef: {
            /** Format: uuid */
            id: string;
            number: number;
            /** Format: uuid */
            project_id: string;
            title: string;
        };
        OrchestratorLogEntry: {
            /** Format: uuid */
            id: string;
            /** @enum {string} */
            source: "external" | "built_in";
            key: components["schemas"]["OrchestratorKey"];
            /**
             * @description The operationId of the request.
             * @example respondToTask
             */
            operation: string;
            task: components["schemas"]["OrchestratorTaskRef"] | null;
            /** Format: uuid */
            workflow_id: string | null;
            /** Format: uuid */
            run_id: string | null;
            /** Format: uuid */
            project_id: string | null;
            /** Format: uuid */
            runner_id: string | null;
            /** @description The body of the request. Its text comes from the orchestrator and is untrusted. */
            request: {
                [key: string]: unknown;
            };
            /**
             * @description The values before the action. Of a proposal, those at the time it was made: accepting
             *     it answers `conflict` when a value it would overwrite changed since.
             */
            before: {
                [key: string]: unknown;
            } | null;
            /**
             * @description The name of each task, project, runner, workflow and priority group that `workflow_id`,
             *     `project_id`, `runner_id`, `request` or `before` mention by ID, by that ID. A task is `#<number> <title>`. What no longer exists
             *     is left out. Untrusted text.
             */
            names: {
                [key: string]: string;
            };
            result: {
                [key: string]: unknown;
            } | null;
            /** @description Untrusted text of the orchestrator. */
            reason: string;
            state: components["schemas"]["OrchestratorEntryState"];
            /** @description Why it was refused or failed. */
            detail: string | null;
            /** @description The person who accepted, declined or took it back. */
            decided_by: components["schemas"]["User"] | null;
            /** Format: date-time */
            decided_at: string | null;
            /** @description The comment of that person. */
            comment: string | null;
            /** Format: date-time */
            created_at: string;
            take_back: components["schemas"]["OrchestratorTakeBack"];
        };
        OrchestratorLogList: {
            items: components["schemas"]["OrchestratorLogEntry"][];
            next_cursor: string | null;
        };
        OrchestratorDecline: {
            comment?: string;
        };
        OrchestratorTakeBackRequest: {
            comment?: string;
            confirm?: boolean;
        };
        /** @enum {string} */
        InstanceColor: "gray" | "blue" | "green" | "yellow" | "orange" | "red" | "purple";
        Instance: {
            /** @example stage */
            label: string | null;
            color: (string & components["schemas"]["InstanceColor"]) | null;
        };
        Problem: {
            /** @example about:blank */
            type: string;
            /**
             * @description A short, fixed text. It does not say why, read `detail` for that.
             * @example The request conflicts with the current state
             */
            title: string;
            /** @example 409 */
            status: number;
            /**
             * @description The reason, for a person. A `conflict` or `invalid_state` carries it when the server knows
             *     one. The text is English and can change, so a program reads `code`.
             * @example The task does not wait on a human step
             */
            detail?: string;
            code: components["schemas"]["ErrorCode"];
            /** @description The fields that failed validation. */
            errors?: components["schemas"]["FieldError"][];
            /** @description The tasks a `commits_may_be_lost` answer is about. */
            tasks?: components["schemas"]["ProblemTask"][];
        };
        ProblemTask: {
            /** Format: uuid */
            id: string;
            number: number;
            title: string;
        };
        /**
         * @description Stable and machine readable. The web app maps it to a message.
         * @example invalid_state
         * @enum {string}
         */
        ErrorCode: "unauthenticated" | "session_required" | "token_limit_reached" | "login_not_allowed" | "origin_not_allowed" | "forbidden" | "not_found" | "validation_failed" | "program_missing" | "conflict" | "invalid_state" | "commits_may_be_lost" | "built_in_workflow" | "payload_too_large" | "rate_limited" | "internal";
        FieldError: {
            /** @example steps[2].outcomes[0].to */
            field: string;
            code: components["schemas"]["FieldErrorCode"];
            /** @example claude-opus */
            detail?: string;
        };
        /**
         * @example unknown_step
         * @enum {string}
         */
        FieldErrorCode: "required" | "invalid_format" | "too_long" | "too_short" | "out_of_range" | "not_unique" | "not_readable" | "unknown_step" | "unknown_provider_account" | "name_in_history" | "provider_account_mismatch" | "invalid_model" | "invalid_thinking" | "unknown_runner" | "unknown_workflow" | "unknown_priority_group" | "reserved_key" | "outcomes_do_not_fit" | "not_a_queue_step" | "not_in_repository" | "in_use" | "unknown_project" | "archived_project" | "invalid_repository_url" | "invalid_ref" | "unknown_task" | "task_canceled" | "dependency_cycle" | "step_cycle";
        CurrentUser: components["schemas"]["User"] & {
            /**
             * @description Version of the running API server, omitted when unknown.
             * @example 0.7.2
             */
            server_version?: string;
        };
        User: {
            /** Format: uuid */
            id: string;
            /** @example octocat */
            github_login: string;
            /** @example Mona Lisa */
            name?: string | null;
            /** Format: uri */
            avatar_url: string;
        };
        /**
         * @description `full` allows all personal token operations. `read` allows reads except
         *     runner sign-in codes. `create_tasks` lists projects and files basic tasks.
         *     All three can read their own access.
         * @enum {string}
         */
        ApiTokenAccess: "full" | "read" | "create_tasks";
        CurrentApiToken: {
            access: components["schemas"]["ApiTokenAccess"];
        };
        /** @description A personal API token without the token itself. */
        ApiToken: {
            access: components["schemas"]["ApiTokenAccess"];
            /** Format: uuid */
            id: string;
            /** @example claude */
            name: string;
            /**
             * Format: date-time
             * @description `null` for a token that does not expire.
             */
            expires_at: string | null;
            /**
             * Format: date-time
             * @description `null` while the token was never used. The time is exact to the minute.
             */
            last_used_at: string | null;
            /** Format: date-time */
            created_at: string;
        };
        ApiTokenCreate: {
            /** @default full */
            access: components["schemas"]["ApiTokenAccess"];
            /** @example claude */
            name: string;
            /**
             * @description Days until the token expires. `null` for a token that does not expire.
             * @enum {integer|null}
             */
            expires_in_days: 30 | 90 | 365 | null;
        };
        ApiTokenCreated: {
            api_token: components["schemas"]["ApiToken"];
            /**
             * @description Shown once.
             * @example wkp_example_token
             */
            token: string;
        };
        ApiTokenList: {
            items: components["schemas"]["ApiToken"][];
        };
        /**
         * @example normal
         * @enum {string}
         */
        Priority: "urgent" | "high" | "normal" | "low";
        /**
         * @description How much the agent of a task asks the person.
         *
         *     - `everything`: the agent asks every point that is unclear.
         *     - `owner_decisions`: the agent asks only what is a decision of the
         *       owner: scope, cost, a public interface or something that cannot be
         *       undone. It looks for every other answer in the repository and the
         *       earlier comments, and decides the rest itself.
         * @example everything
         * @enum {string}
         */
        AskLevel: "everything" | "owner_decisions";
        /**
         * @description Stable identity of a step inside its workflow. `next`, `done`, `canceled` and `backlog` are reserved.
         * @example review
         */
        StepKey: string;
        /**
         * @description A repository on GitHub, in the SSH or the HTTPS form.
         * @example git@github.com:example/shop-api.git
         */
        RepositoryUrl: string;
        Project: {
            /** Format: uuid */
            id: string;
            /** @example shop-api */
            name: string;
            repository_url: components["schemas"]["RepositoryUrl"];
            /** @example main */
            default_branch: string;
            /** Format: uuid */
            workflow_id: string;
            /** @description The runners that may work on this project. Empty means every runner. */
            runner_ids: string[];
            archived: boolean;
            /** @description Whether the repository is private. An account serves a public project only when it has `public_projects`. Unknown counts as public. */
            private: boolean;
            /** @description The level a new task of the project starts with. Changing it does not change existing tasks. */
            default_ask_level: components["schemas"]["AskLevel"];
            push_rule: components["schemas"]["PushRule"];
            /**
             * Format: uuid
             * @description The priority group of the project. `null` without one of its own.
             */
            priority_group_id: string | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
            /**
             * @description The last look at the default branch. `null` when the server has no
             *     GitHub App or did not look yet.
             */
            default_branch_checks?: components["schemas"]["DefaultBranchChecks"] | null;
        };
        /**
         * @description `red`: a check of the head commit failed. `pending`: none failed and one
         *     still runs. `green`: every check passed. `unknown`: the commit has no
         *     check run. `no_access`: the GitHub App is not installed on the
         *     repository, so nothing is held.
         * @enum {string}
         */
        DefaultBranchState: "red" | "pending" | "green" | "unknown" | "no_access";
        DefaultBranchChecks: {
            state: components["schemas"]["DefaultBranchState"];
            /** @description The head commit of the last look. Empty without access. */
            head_sha: string;
            /** Format: date-time */
            checked_at: string;
            /** @description Why the last look got no answer. The state and the hold are those of the look before. */
            error?: string | null;
            /** @description The failed checks. While a hold lasts they stay until the branch is green. */
            red_checks: components["schemas"]["RedCheck"][];
            /** @description Set while the merges are held, also after a lift. */
            merge_hold?: components["schemas"]["MergeHold"] | null;
        };
        RedCheck: {
            name: string;
            /** @description The page of the check run, or empty. */
            url: string;
        };
        MergeHold: {
            /** Format: date-time */
            since: string;
            /**
             * Format: date-time
             * @description Set when a person lifted the hold. Merges go on.
             */
            lifted_at?: string | null;
            /** Format: uuid */
            repair_task_id?: string | null;
            /** Format: int64 */
            repair_task_number?: number | null;
        };
        /** @description What the runner checks over the commits of the task branch (`origin/<default branch>..HEAD`) right before it pushes. A violation stops the push and fails the run with the commits or paths named, so the repeat of the step can fix them. Every part is off by default. */
        PushRule: {
            /**
             * @description Every commit has a `Signed-off-by` trailer.
             * @default false
             */
            require_signoff: boolean;
            /**
             * @description Every commit is signed, with GPG, SSH or X.509. The runner looks for the signature in the commit itself and does not check whose key signed it.
             * @default false
             */
            require_signature: boolean;
            /**
             * @description Patterns in the style of a `.gitignore` file. A commit that changes a path that matches one is not pushed. A leading `!` takes a path out again, the last matching pattern wins.
             * @default []
             */
            blocked_paths: string[];
        };
        /** @description The same as `PushRule`. A part left out is off. */
        PushRuleWrite: {
            /** @default false */
            require_signoff: boolean;
            /** @default false */
            require_signature: boolean;
            /** @default [] */
            blocked_paths: string[];
        };
        PriorityGroup: {
            /** Format: uuid */
            id: string;
            /** @example Customer work */
            name: string;
            /**
             * @description The number of the group, its place in the list.
             * @example 1
             */
            position: number;
            /**
             * @description The projects of the group that are not archived.
             * @example 2
             */
            project_count: number;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        PriorityGroupList: {
            items: components["schemas"]["PriorityGroup"][];
        };
        PriorityGroupCreate: {
            /** @example Customer work */
            name: string;
        };
        PriorityGroupUpdate: {
            /** @example Customer work */
            name?: string;
            /** @example 1 */
            position?: number;
        };
        ProjectPriorityGroup: {
            /**
             * Format: uuid
             * @description `null` takes the project out of its group.
             */
            priority_group_id: string | null;
        };
        /** @description The priority group a task counts in. */
        PriorityGroupPlace: {
            /** @example 3 */
            number: number;
            /**
             * @description `null` when the project has no group of its own and counts as in the last one.
             * @example Customer work
             */
            name: string | null;
        };
        ProjectCreate: {
            name: string;
            repository_url: components["schemas"]["RepositoryUrl"];
            /** @default main */
            default_branch: string;
            /** Format: uuid */
            workflow_id: string;
            runner_ids?: string[];
            /** @default false */
            private: boolean;
            /** @description Defaults to `everything`. */
            default_ask_level?: components["schemas"]["AskLevel"];
            push_rule?: components["schemas"]["PushRuleWrite"];
        };
        ProjectUpdate: {
            name?: string;
            repository_url?: components["schemas"]["RepositoryUrl"];
            default_branch?: string;
            /** Format: uuid */
            workflow_id?: string;
            runner_ids?: string[];
            archived?: boolean;
            private?: boolean;
            default_ask_level?: components["schemas"]["AskLevel"];
            push_rule?: components["schemas"]["PushRuleWrite"];
        };
        ProjectList: {
            items: components["schemas"]["Project"][];
            next_cursor: string | null;
        };
        BoardColumn: {
            /**
             * @description `state`: one of the fixed states, `key` is the state. `step`: a step of the workflow, `key` is its key.
             * @enum {string}
             */
            kind: "state" | "step";
            /** @example implement */
            key: string;
            /** @description The name of the step. `null` for a state, the web app has the text. */
            name?: string | null;
            step_type?: (string & components["schemas"]["StepType"]) | null;
            /** @example 3 */
            count: number;
            /** @description The first 50, highest priority first. With `q`, in the order of the search. */
            tasks: components["schemas"]["TaskSummary"][];
        };
        Board: {
            /** Format: uuid */
            project_id: string;
            /** Format: uuid */
            workflow_id: string;
            /** @description Order: `backlog`, `new`, the steps, `needs_attention`, `done`, `canceled`. */
            columns: components["schemas"]["BoardColumn"][];
            /**
             * @description The matches of `q` that are not on this board: tasks of other
             *     projects or releases. Only with `q`.
             * @example 3
             */
            hidden_matches?: number;
        };
        /**
         * @description See "Steps" in the description of the API.
         * @enum {string}
         */
        StepType: "agent" | "human" | "check" | "queue";
        /**
         * @description `approval`: accept or reject with a comment. `answers`: answer the
         *     questions of the agent step before. `action`: do something outside and
         *     confirm.
         * @enum {string}
         */
        HumanKind: "approval" | "answers" | "action";
        /**
         * @description `wait_for_ci`: waits until the checks of the pull request end.
         *     `merge_pull_request`: squash merges the pull request. It waits while the pull request is a draft.
         *     `wait_for_merge`: waits until somebody merged it.
         * @enum {string}
         */
        CheckAction: "wait_for_ci" | "merge_pull_request" | "wait_for_merge";
        /** @description Where a task goes when a step ends with this outcome. */
        Outcome: {
            /**
             * @description The key of the outcome. An agent step cannot define `blocked`, it is reserved.
             * @example changes_requested
             */
            key: string;
            /**
             * @description The key of a step, `next` for the step after this one, `done` or `canceled`.
             * @example implement
             */
            to: string;
        };
        /**
         * @description The result the agent of a step may return. `work` allows a description, questions, a pull request, new
         *     tasks and suggestions. `judgment` allows no new tasks and no suggestions.
         * @enum {string}
         */
        ResultSchema: "work" | "judgment";
        /**
         * @description How much the program thinks before it answers. Each level is passed to the program as its own level of
         *     the same name. A choice without a level uses the default of the program.
         * @example high
         * @enum {string}
         */
        ThinkingLevel: "low" | "medium" | "high";
        /**
         * @description What runs a step: the agent program and, optionally, the account, the model and the thinking level. The server resolves it
         *     against the accounts on the runners when the step starts.
         */
        RunChoice: {
            provider: components["schemas"]["AgentType"];
            /**
             * @description The name of a provider account of the family the provider fits. Without it, any account of the
             *     provider may run the step, the one with the most left first.
             * @example claude-a
             */
            account?: string;
            /**
             * @description The model the program starts with. Without it, the program uses its own default. `known_models` of
             *     `GET /provider-accounts` lists the names the programs offer, and any other name that fits the
             *     pattern is accepted.
             * @example opus
             */
            model?: string;
            /**
             * @description The thinking level the program starts with. Without it, the program uses its own default.
             *     `thinking_levels` of `GET /provider-accounts` lists the levels per provider. A session belongs to one
             *     level: when the level of a choice changes, a new session starts.
             */
            thinking?: components["schemas"]["ThinkingLevel"];
        };
        AgentStep: {
            /** @description Zero or 4000 through 128000 characters. */
            command_output_chars?: number | null;
            /** Format: int64 */
            run_warning_tokens?: number | null;
            /** Format: int64 */
            run_stop_tokens?: number | null;
            /** Format: int64 */
            task_limit_tokens?: number | null;
            /**
             * @description What runs the step. Without it, the step takes `default_run` of the settings, and without that any
             *     signed-in account of any provider with the default model of the program.
             */
            run?: components["schemas"]["RunChoice"];
            /**
             * @description Choices the scheduler tries in this order when the account of `run` cannot take the run now: at its
             *     limit, below its reserve, paused, not signed in or not on a runner with a free slot. A fallback never
             *     uses paid usage by itself and never changes the rights, the budget or the round limits of the task.
             * @example [
             *       {
             *         "provider": "codex"
             *       }
             *     ]
             */
            fallbacks?: components["schemas"]["RunChoice"][];
            /** @description Let the runner publish reviewed work on open_pr. Custom workflows default to false. */
            runner_publication?: boolean;
            /**
             * @description The step judges the work of others, such as a review. With the setting `independent_family` on, it
             *     never runs on an account of a model family that wrote on the task in a step that is not independent.
             */
            independent?: boolean;
            /**
             * @description What the agent of this step is told to do. The server adds the rules of the workflow, the task, the
             *     comments and the result contract.
             * @example Implement the plan in the description of the task.
             */
            instruction: string;
            /** @default work */
            result_schema: components["schemas"]["ResultSchema"];
            /** @default 3600 */
            timeout_seconds: number;
            /**
             * @description The agent gets read-only copies of the repositories of all other projects that are not archived, as far as the runner allows them.
             * @default false
             */
            read_other_repositories: boolean;
            /**
             * @description The runner pushes the branch after the step. Off for steps that only read, such as a review. A step with `push` off that leaves a commit fails.
             * @default true
             */
            push: boolean;
        };
        HumanStep: {
            kind: components["schemas"]["HumanKind"];
            /** @description What the person is asked to do. */
            instruction?: string;
            /**
             * @description For the kind `answers`. The step ends at once with `answered` when the last agent step the task ran asked nothing.
             * @default false
             */
            skip_without_questions: boolean;
            /**
             * @description For the kind `approval`, not together with `skip_for_user_tasks`.
             *     Only a signed-in person approves or rejects: an API token is answered
             *     with `session_required`. The description of a task cannot change
             *     while it stands on the step.
             * @default false
             */
            person_only: boolean;
        };
        CheckStep: {
            action: components["schemas"]["CheckAction"];
            /** @default 7200 */
            timeout_seconds: number;
        };
        Step: {
            key: components["schemas"]["StepKey"];
            /** @example Review */
            name: string;
            type: components["schemas"]["StepType"];
            agent?: components["schemas"]["AgentStep"];
            human?: components["schemas"]["HumanStep"];
            check?: components["schemas"]["CheckStep"];
            /**
             * @description The outcomes of the step. An agent step has free keys, and the
             *     result of the agent names one. A human step has the keys of its
             *     kind. A check step has `ok` and `failed`. A queue step has one
             *     outcome.
             */
            outcomes: components["schemas"]["Outcome"][];
            /**
             * @description How often a task may enter this step. Entries after a return that counts no visit, such as one for a
             *     conflict with the default branch, are not counted.
             * @example 5
             */
            max_visits?: number | null;
            /**
             * @description A task a person created skips this step and goes to the step after
             *     it. Every other task enters it. Used for triage.
             * @default false
             */
            skip_for_user_tasks: boolean;
        };
        Workflow: {
            /** Format: uuid */
            id: string;
            /** @example Default */
            name: string;
            /**
             * @description Counts up with every change. A replace sends it, so two people do not overwrite each other.
             * @example 3
             */
            version: number;
            /**
             * @description The newest revision: the rules and steps as they are now. A change of the rules or steps adds one, a change
             *     of only output and token limits, `run`, `fallbacks` or `timeout_seconds` does not.
             * @example 2
             */
            revision: number;
            /** @description The built-in workflow a copy came from. `null` for every other workflow. */
            origin: components["schemas"]["WorkflowOrigin"] | null;
            /** @description The rules of every agent step of the workflow. The brief of a run starts with them. */
            rules: string;
            /**
             * @description The workflow comes with the release. Its name, rules and steps are read only: a replace may change only
             *     output and token limits, `run`, `fallbacks` and `timeout_seconds` of its agent steps.
             */
            built_in: boolean;
            /**
             * @description The version of the server a built-in workflow comes with. `null` for a workflow of a person.
             * @example 0.9.0
             */
            release: string | null;
            steps: components["schemas"]["Step"][];
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        WorkflowOrigin: {
            /** Format: uuid */
            workflow_id: string;
            /** @example Default */
            name: string;
            /**
             * @description The revision of the built-in workflow that was copied.
             * @example 1
             */
            revision: number;
        };
        WorkflowCopy: {
            /** @description The name of the copy. Without it, `<name> (own)`. */
            name?: string;
        };
        WorkflowRevision: {
            /** Format: uuid */
            workflow_id: string;
            /** @example 2 */
            number: number;
            /**
             * @description The name of the workflow today.
             * @example Default
             */
            name: string;
            rules: string;
            /** @description The steps of the revision with the run settings of today. */
            steps: components["schemas"]["Step"][];
        };
        WorkflowDiffLine: {
            /**
             * @description `added`: only in the workflow. `removed`: only in the built-in workflow.
             * @enum {string}
             */
            kind: "same" | "added" | "removed";
            text: string;
        };
        WorkflowDiffSection: {
            /** @enum {string} */
            kind: "rules" | "step" | "order";
            /** @description The key of the step, for a section of the kind `step`. */
            key: string | null;
            lines: components["schemas"]["WorkflowDiffLine"][];
        };
        WorkflowComparison: {
            origin: components["schemas"]["WorkflowOrigin"];
            /** @description The sections that differ. Empty when the workflow has the text of the built-in one. */
            sections: components["schemas"]["WorkflowDiffSection"][];
        };
        WorkflowWrite: {
            name: string;
            /** @description The rules of every agent step. Without it, the workflow takes the rules of the release. */
            rules?: string;
            steps: components["schemas"]["Step"][];
        };
        WorkflowReplace: {
            name: string;
            /** @description The version that was read. */
            version: number;
            /** @description The rules of every agent step. Without it, the workflow keeps its rules. */
            rules?: string;
            steps: components["schemas"]["Step"][];
        };
        WorkflowList: {
            items: components["schemas"]["Workflow"][];
            next_cursor: string | null;
        };
        /**
         * @description The agent program a runner starts.
         * @example claude
         * @enum {string}
         */
        AgentType: "claude" | "codex" | "opencode" | "antigravity";
        /**
         * @description How many runs of one account the runner runs at once. The account of a capacity is not part of it: a
         *     capacity that has an account keeps it. A new capacity, and one without an account that is written again,
         *     gets the only account of the family of its program. With none or several it has no account, and no run
         *     starts on it. No account is created. A new capacity with 0 slots is not stored. Accounts are put on and
         *     replaced on the Providers page or with `PUT /provider-accounts/{name}/runners/{runner_id}`. A runner can
         *     hold several accounts of Claude Code and of Codex: `account` then says which one is meant. An entry
         *     without it means the only account of that agent type. When the runner has several, the answer is `422`
         *     and names them, so a client that does not know of them cannot remove one by accident. An account the
         *     runner does not have is a `422` too.
         */
        RunnerCapacity: {
            agent_type: components["schemas"]["AgentType"];
            /** @example 2 */
            slots: number;
            /** @example claude-a */
            account?: string;
        };
        /** @enum {string} */
        RunnerSignInState: "signed_in" | "signed_out" | "unknown";
        /**
         * @description `subscription`: the program is signed in with a subscription. `api_key`: the host sets an API key in its
         *     environment, which is its own kind and never stands in for a subscription.
         * @enum {string}
         */
        RunnerSignInKind: "subscription" | "api_key";
        /**
         * @description What the runner reported about the login of the agent program on its host. `unknown` while the runner
         *     reports nothing, for an older runner and for a program without a login of its own. No credential is part
         *     of it.
         */
        RunnerSignIn: {
            /**
             * @description Read only. The server asked the runner for this state and waits for the answer, at most 75 seconds. The other fields hold what was stored before.
             * @example false
             */
            checking: boolean;
            state: components["schemas"]["RunnerSignInState"];
            kind: components["schemas"]["RunnerSignInKind"] | null;
            /**
             * Format: date-time
             * @description When the sign-in ends, when the program says so.
             */
            ends_at: string | null;
            /** @description A fixed code that says why the state is not `signed_in`, such as `program_missing` (the latest runner report omits this program, state `unknown`), `not_signed_in` (including a rejected login), `incomplete_credentials` (Codex has no usable stored access token or API key), `status_failed`, `status_timeout` or `runner_outdated`. `runner_outdated` means the runner is too old to use a further account. */
            reason: string | null;
            /**
             * Format: date-time
             * @description When the server received the state.
             */
            checked_at: string | null;
        };
        /** @description A capacity of a runner with the sign-in state of its host. Read only. */
        RunnerCapacityState: {
            agent_type: components["schemas"]["AgentType"];
            /** @example 2 */
            slots: number;
            /**
             * @description `null` means no account, and no run starts.
             * @example claude-a
             */
            account: string | null;
            sign_in: components["schemas"]["RunnerSignIn"];
            /**
             * @description The command to run on the host to sign this account in. `null` for a program that has none.
             * @example windkraft-runner sign-in claude work-2
             */
            sign_in_command: string | null;
        };
        SignInStart: {
            agent_type: components["schemas"]["AgentType"];
            /** @description The account to sign in. Without it, the account with the default login of the program. */
            account?: string;
        };
        /**
         * @description `starting`: the runner started the command. `waiting`: link and code are shown, the person enters the code.
         *     `succeeded`, `failed`, `expired` and `canceled` are the ends.
         * @enum {string}
         */
        SignInProgress: "starting" | "waiting" | "succeeded" | "failed" | "expired" | "canceled";
        /** @description A sign-in to an agent program that the runner runs on its host. It lives in the memory of the server. */
        SignIn: {
            /** Format: uuid */
            id: string;
            agent_type: components["schemas"]["AgentType"];
            /** @description The account that signs in. Empty when the runner has none for the default login. */
            account: string;
            state: components["schemas"]["SignInProgress"];
            /** @description The link of the vendor. Set while the state is `waiting`. */
            url: string | null;
            /** @description The one-time code the person enters at the vendor. Valid only for the login that was just started. Set while the state is `waiting`. */
            user_code: string | null;
            /**
             * Format: date-time
             * @description When the server ends the sign-in.
             */
            expires_at: string;
            /** @description A fixed code that says why a sign-in failed. */
            reason: string | null;
        };
        Runner: {
            /** Format: uuid */
            id: string;
            /** @example workstation */
            name: string;
            /** @description `false` pauses the runner. It gets no new work, running work finishes, and a task that cannot leave it safely waits until it is enabled again. When `enabled` is `false` and `live_runs` and `live_checks` are both 0, the machine can be switched off. The hours of a runner never change it. */
            enabled: boolean;
            /** @description The hours in which the runner takes work. `null` while it always does. */
            hours: components["schemas"]["RunnerHours"] | null;
            /**
             * Format: date-time
             * @description When the runner takes work again by its hours. `null` while it is inside them or has none. It is set for a paused runner too.
             */
            outside_hours_until: string | null;
            /** @description The runs that are starting or running on the runner. */
            live_runs: number;
            /** @description The checks the runner got and has not answered. */
            live_checks: number;
            /** @description Whether the runs of this runner get a read-only token for this API, in the variable WINDKRAFT_TOKEN. */
            read_access: boolean;
            /** @description The runner priority. When several runners could take a run, the one with the higher number gets it. */
            priority: number;
            connected: boolean;
            /** Format: date-time */
            last_seen_at?: string | null;
            /** @example 0.1.0 */
            version?: string | null;
            /** @description The agent programs the runner found on its host. */
            agent_types?: components["schemas"]["AgentType"][];
            capacity: components["schemas"]["RunnerCapacityState"][];
            /** @description What the runner found missing on its host at start, for example the GitHub login. */
            problems: string[];
            /** @description Set while the runner refused a run and gets no new one. A failed check of the repository shows in `refused_projects` instead, except from a runner of an earlier version. `null` otherwise. */
            refused?: components["schemas"]["RunnerRefusal"] | null;
            /** @description The projects the runner gets no run of, because the check of their repository failed on it. Sorted by name, and only those whose time has not ended. Absent when there is none. */
            refused_projects?: components["schemas"]["RunnerProjectRefusal"][];
            /** @description Set while the host of the runner cannot prepare runs. The runner gets no new run until its own check passes. `null` otherwise. */
            not_ready?: components["schemas"]["RunnerNotReady"] | null;
            /** @description The latest sample of the host. `null` while the runner is not connected or has not sent one. */
            metrics?: components["schemas"]["RunnerMetrics"] | null;
            /** @description Whether the agents of the runner run in a box, as its last connection said. Absent for a runner that never said it: one of an earlier release, or one that never connected. */
            boundary?: components["schemas"]["RunnerBoundary"];
            /** @description What the runner reported it runs on when it connected last. `null` for a runner that did not say it: one of an earlier release, one on another system, or one that never connected. */
            platform?: components["schemas"]["RunnerPlatform"] | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        /**
         * @description What a runner runs on. The runner checks in this order, only on Linux: `kubernetes` when
         *     `KUBERNETES_SERVICE_HOST` is set, `wsl` when the kernel release names Microsoft, else `linux`.
         *     It reports nothing when it cannot read the kernel release.
         * @enum {string}
         */
        RunnerPlatform: "wsl" | "kubernetes" | "linux";
        /** @description The box that keeps agents away from the logins of the runner. */
        RunnerBoundary: {
            /**
             * @description `active`: every agent runs in a box. `off`: the operator allows runs without a box, so
             *     agents can read the logins of the runner. `unavailable`: no box can be built and the
             *     runner refuses runs.
             * @enum {string}
             */
            state: "active" | "off" | "unavailable";
            /** @description Why no box can be built. Absent while `state` is `active`. */
            reason?: string;
        };
        /** @description A runner that refused a run because its preflight failed. The scheduler gives it no run until `until`, or until it connects again. A failed check of the repository shows in `refused_projects` instead, except from a runner of an earlier version. */
        RunnerRefusal: {
            reason: string;
            /** Format: date-time */
            until: string;
        };
        /** @description The check of the repository of a project failed on a runner. The scheduler gives the runner no run of the project until `until`, or until it connects again. Other projects go on. */
        RunnerProjectRefusal: {
            /** Format: uuid */
            project_id: string;
            project_name: string;
            reason: string;
            /** Format: date-time */
            until: string;
        };
        /**
         * @description Why a runner cannot prepare runs. `login`: git cannot sign in to the Git
         *     host. `host_key`: the SSH host key does not verify. `network`: the Git
         *     host cannot be reached. `disk`: the disk is full or nearly full,
         *     read-only or broken.
         *     `preflight`: the check of the host failed (agent program, required
         *     plugin or commit signing).
         * @enum {string}
         */
        RunnerNotReadyCause: "login" | "host_key" | "network" | "disk" | "preflight";
        /** @description A runner whose host cannot prepare runs. */
        RunnerNotReady: {
            cause: components["schemas"]["RunnerNotReadyCause"];
            /** @description The text of the error. */
            reason: string;
            /** Format: date-time */
            since: string;
        };
        /** @description A runner that is not ready and that a task waits for. */
        TaskRunnerNotReady: {
            /** Format: uuid */
            runner_id: string;
            name: string;
            cause: components["schemas"]["RunnerNotReadyCause"];
            reason: string;
            /** Format: date-time */
            since: string;
        };
        /** @description The latest sample of the host of a runner. A value the runner could not read is `null`. */
        RunnerMetrics: {
            /**
             * Format: date-time
             * @description When the server received the sample.
             */
            sampled_at: string;
            /**
             * Format: double
             * @example 12.5
             */
            cpu_percent: number | null;
            /**
             * Format: int64
             * @example 3328599654
             */
            memory_used_bytes: number | null;
            /**
             * Format: int64
             * @example 17179869184
             */
            memory_total_bytes: number | null;
            /**
             * Format: int64
             * @description Used bytes of the volume of the workspace directory of the runner.
             */
            disk_used_bytes: number | null;
            /**
             * Format: int64
             * @description Size of the volume of the workspace directory of the runner.
             */
            disk_total_bytes: number | null;
            /**
             * Format: int64
             * @description Seconds since the runner process started, not the uptime of the host.
             */
            uptime_seconds: number | null;
        };
        /** @enum {string} */
        RunnerMetricsRange: "1h" | "24h" | "7d" | "30d" | "365d";
        /**
         * @description The samples of one bucket. CPU, memory used and disk used are averages, the totals and the uptime are
         *     maxima. A value no sample of the bucket had is `null`.
         */
        RunnerMetricsPoint: {
            /**
             * Format: date-time
             * @description The start of the bucket.
             */
            at: string;
            /** Format: double */
            cpu_percent: number | null;
            /** Format: double */
            memory_used_bytes: number | null;
            /** Format: int64 */
            memory_total_bytes: number | null;
            /** Format: double */
            disk_used_bytes: number | null;
            /** Format: int64 */
            disk_total_bytes: number | null;
            /** Format: int64 */
            uptime_seconds: number | null;
        };
        RunnerMetricsSeries: {
            range: components["schemas"]["RunnerMetricsRange"];
            /** @example 600 */
            bucket_seconds: number;
            points: components["schemas"]["RunnerMetricsPoint"][];
        };
        RunnerWrite: {
            name: string;
            enabled: boolean;
            /** @description Whether the runs of this runner get a read-only token for this API, in the variable WINDKRAFT_TOKEN. */
            read_access: boolean;
            /** @description The runner priority: when several runners could take a run, the one with the higher number gets it. Left out, a new runner gets 0 and a replace keeps the stored value. */
            priority?: number;
            capacity: components["schemas"]["RunnerCapacity"][];
            /** @description The hours in which the runner takes work. `null` removes them. Left out, a new runner has none and a replace keeps the stored ones. */
            hours?: components["schemas"]["RunnerHours"] | null;
        };
        /** @description The hours in which a runner takes work: it does while any window is open. Outside them it gets no new run and no new check, and running work finishes. */
        RunnerHours: {
            /**
             * @description An IANA time zone name. The clock of this zone counts.
             * @example Europe/Berlin
             */
            time_zone: string;
            windows: components["schemas"]["RunnerHoursWindow"][];
        };
        /** @description One window on some weekdays. An end that is not later than the start is on the next day, and the window belongs to the day it starts: `00:00` to `00:00` is the whole day. The end minute no longer counts. */
        RunnerHoursWindow: {
            days: components["schemas"]["RunnerHoursDay"][];
            /** @example 18:00 */
            from: string;
            /** @example 23:00 */
            to: string;
        };
        /** @enum {string} */
        RunnerHoursDay: "mon" | "tue" | "wed" | "thu" | "fri" | "sat" | "sun";
        RunnerWithToken: {
            runner: components["schemas"]["Runner"];
            /**
             * @description Shown once.
             * @example wkr_example_token
             */
            token: string;
        };
        RunnerList: {
            items: components["schemas"]["Runner"][];
            next_cursor: string | null;
        };
        /**
         * @description See "Life of a task" in the description of the API.
         * @example active
         * @enum {string}
         */
        TaskState: "backlog" | "new" | "active" | "needs_attention" | "done" | "canceled";
        /**
         * @description What an `active` task does on its step. `waiting`: for a slot or for its
         *     runner. `running`: a run is alive, see `current_run_id`.
         *     `waiting_for_person`: see `pending_request`. `checking`: a check runs.
         * @enum {string}
         */
        StepStatus: "waiting" | "running" | "waiting_for_person" | "checking";
        /** @enum {string} */
        TaskAction: "respond" | "defer" | "activate" | "retry" | "move" | "rebind" | "cancel" | "pass_on" | "hold" | "end_hold" | "start_anyway" | "reopen";
        TaskHoldCreate: {
            reason: string;
            /**
             * Format: uuid
             * @description A task the held task waits for. The hold ends when it is done or canceled.
             */
            until_task_id?: string | null;
        };
        TaskHold: {
            reason: string;
            until_task: components["schemas"]["TaskHoldUntil"] | null;
            held_by: components["schemas"]["TaskHoldAuthor"];
            /** Format: date-time */
            created_at: string;
        };
        TaskHoldUntil: {
            /** Format: uuid */
            id: string;
            number: number;
            /** Format: uuid */
            project_id: string;
            title: string;
            state: components["schemas"]["TaskState"];
        };
        /** @description Who holds or moved the task, a person or the orchestrator. */
        TaskHoldAuthor: {
            by_orchestrator: boolean;
            user?: components["schemas"]["User"];
        };
        TaskPassOn: {
            reason: string;
            /** @description How urgent the item is for the person, `normal` without it. Only the orchestrator may send it, under the rules of `setTaskLevel`. When it is refused, the item is not passed on. */
            level?: components["schemas"]["NotificationLevel"];
        };
        TaskLevelSet: {
            level: components["schemas"]["NotificationLevel"];
        };
        NotificationPreferences: {
            /** @description Whether what waits with the orchestrator, and runners that are not ready or not connected, are sent too. While the orchestrator is on, what waits with it goes to the webhook only, as its level is `normal`. */
            include_orchestrator: boolean;
            /** @description The hours of every day in which only urgent messages are pushed, or `null` for none. The webhook is not held back. */
            quiet_hours: components["schemas"]["QuietHours"] | null;
            /**
             * Format: date-time
             * @description Until then only urgent messages are pushed. It must be in the future when it is set. A time that has passed reads as `null`.
             */
            away_until: string | null;
        };
        /** @description One range of the day, in a time zone. It runs over midnight when `from` is later than `to`. */
        QuietHours: {
            /**
             * @description The start as `HH:MM`, different from `to`.
             * @example 22:00
             */
            from: string;
            /**
             * @description The end as `HH:MM`. It is no longer quiet at this minute.
             * @example 07:00
             */
            to: string;
            /**
             * @description The IANA name of the time zone.
             * @example Europe/Berlin
             */
            time_zone: string;
        };
        /**
         * @description How urgent an item is that needs a person. `normal`: it waits in the
         *     inbox and nothing is pushed. `important`: it is pushed after 2 minutes,
         *     unless it is answered by then. `urgent`: it is pushed at once, also in
         *     quiet hours and during an absence.
         * @enum {string}
         */
        NotificationLevel: "normal" | "important" | "urgent";
        /**
         * @description Who acts next on a waiting item.
         * @enum {string}
         */
        AttentionAudience: "person" | "orchestrator";
        /**
         * @description Why a waiting item needs a person. `passed_on`: it was passed on, see
         *     `passed_on_reason`. `action`: only a person does the work of the step.
         *     `person_only`: only a signed-in person approves the step. `limit`: the
         *     task used a limit. `authority`: the authority of the orchestrator asks
         *     first or forbids it. `authority` is never set while the orchestrator is off: an item
         *     without another reason has null then. `no_reaction`: the orchestrator did
         *     not react, see `no_reaction_since`. `orchestrator_limit`: its daily cost
         *     limit is reached.
         * @enum {string}
         */
        PersonReason: "passed_on" | "action" | "person_only" | "limit" | "authority" | "no_reaction" | "orchestrator_limit";
        /**
         * @description Why a task is in `needs_attention`. `limit_reached`: the task used its cost, run or run time limit, see
         *     `limits_effective`. Raise the limit of the task or the default in the settings, then retry.
         *     `dependency_canceled`: a task it depends on was canceled. Remove the dependency and retry, or start anyway.
         *     `brief_too_large`: the start of a run is above the size limit of the runner protocol, so no run starts.
         * @enum {string}
         */
        AttentionReason: "run_failed" | "visit_limit" | "step_missing" | "stopped" | "runner_lost" | "check_timeout" | "check_error" | "agent_blocked" | "limit_reached" | "dependency_canceled" | "brief_too_large";
        /**
         * @description `user`: a person, also one who accepted an incoming item. `agent`: an
         *     agent step of another task, through `new_tasks` or `suggestions`.
         *     `source`: an incoming item whose rule started it by itself.
         *     `orchestrator`: the orchestrator. `system`: Windkraft itself, such as the
         *     repair task of a red default branch.
         * @enum {string}
         */
        TaskCreator: "user" | "agent" | "source" | "orchestrator" | "system";
        /**
         * @description How the person answers. `text`: free text. `single`: pick one option.
         *     `multiple`: pick any number of the options, also none. A question without a kind is
         *     `text`.
         * @enum {string}
         */
        QuestionKind: "text" | "single" | "multiple";
        QuestionOption: {
            /** @example Cursor */
            label: string;
            description?: string;
        };
        Question: {
            /** @example q1 */
            id: string;
            /** @example Pagination */
            title: string;
            body: string;
            kind?: components["schemas"]["QuestionKind"];
            /**
             * @description The options of a `single` or `multiple` question: 2 to 10, with
             *     labels that differ after trimming. Absent or empty for `text`.
             */
            options?: components["schemas"]["QuestionOption"][];
            /**
             * @description The labels of the options the agent recommends, each one an option of
             *     the question, none twice. `single` allows at most one. Absent or empty
             *     for `text`.
             */
            recommended_options?: string[];
            /**
             * @description For a `text` question, the answer the agent recommends. For a `single`
             *     or `multiple` question, the reason for the recommended options.
             */
            recommended?: string;
        };
        /** @description What a human step asks of a person. */
        HumanRequest: {
            /**
             * Format: uuid
             * @description New every time the task enters the step, and when the title or the
             *     description changes while an approval waits.
             */
            id: string;
            kind: components["schemas"]["HumanKind"];
            instruction?: string;
            questions?: components["schemas"]["Question"][];
            /**
             * @description The outcome keys the person can choose. Fixed per kind.
             * @example [
             *       "approve",
             *       "reject"
             *     ]
             */
            outcomes: string[];
        };
        Answer: {
            question_id: string;
            /**
             * @description Required for a `text` question. An optional note on a `single` or
             *     `multiple` question.
             */
            answer?: string;
            /**
             * @description The labels of the chosen options. Absent or empty for a `text`
             *     question. Exactly one for `single`, each an option of the question,
             *     none twice. At least one for `multiple`, unless `none_selected` is
             *     `true` or `answer` holds a note.
             */
            selected?: string[];
            /**
             * @description The person leaves this decision to the agent. Valid for every kind
             *     of question. When it is `true`, `answer` and `selected` must be
             *     absent or empty, and `none_selected` must be absent or `false`.
             */
            decide_yourself?: boolean;
            /**
             * @description The person chose none of the options on purpose. Only for a
             *     `multiple` question. When it is `true`, `selected` must be absent or
             *     empty, and `answer` may hold a note.
             */
            none_selected?: boolean;
        };
        HumanResponse: {
            /** Format: uuid */
            request_id: string;
            /** @example approve */
            outcome: string;
            /** @description Required for `reject`. */
            comment?: string;
            answers?: components["schemas"]["Answer"][];
            /**
             * @description Answers each question of the request that has no entry in `answers`
             *     with "decide yourself".
             */
            decide_all_open?: boolean;
            /** @description Why the task is not needed. Valid only for an outcome that ends the task in `canceled`. */
            cancel_reason?: components["schemas"]["CancelReason"];
        };
        /**
         * @description Why a task was canceled or rejected.
         * @enum {string}
         */
        CancelReason: "duplicate" | "not_wanted";
        TaskCancel: {
            reason?: components["schemas"]["CancelReason"];
        };
        /** @description The short form of a task, for lists, the inbox and the board. */
        TaskSummary: {
            /** Format: uuid */
            id: string;
            /**
             * @description Short number for people, unique in the instance.
             * @example 42
             */
            number: number;
            /** Format: uuid */
            project_id: string;
            /** @example Add cursor pagination to the order list */
            title: string;
            priority: components["schemas"]["Priority"];
            /** @description The priority group of the project of the task. `null` while there are no priority groups. */
            priority_group: components["schemas"]["PriorityGroupPlace"] | null;
            state: components["schemas"]["TaskState"];
            /** @description The step the task stands on, or stood on when it left `active`. */
            step_key?: (string & components["schemas"]["StepKey"]) | null;
            step_status?: (string & components["schemas"]["StepStatus"]) | null;
            /**
             * Format: uuid
             * @description The live run, for the link to the terminal.
             */
            current_run_id?: string | null;
            /** @description Set when the task came from a suggestion of an agent. */
            suggestion_target?: (string & components["schemas"]["SuggestionTarget"]) | null;
            attention_audience?: components["schemas"]["AttentionAudience"];
            person_reason?: (string & components["schemas"]["PersonReason"]) | null;
            /** @description What the person needs to decide or do, as the one who passed the item on wrote it. */
            passed_on_reason?: string;
            /**
             * Format: date-time
             * @description Since when the item waited for the orchestrator. Set for `no_reaction` and `orchestrator_limit`.
             */
            no_reaction_since?: string | null;
            /** @description The open hold of a task that waits on purpose or is held in the backlog, or `null`. */
            hold?: components["schemas"]["TaskHold"] | null;
            attention_reason?: (string & components["schemas"]["AttentionReason"]) | null;
            /**
             * Format: uuid
             * @description The runner the task is bound to.
             */
            runner_id?: string | null;
            created_by: components["schemas"]["TaskCreator"];
            /**
             * @description The release the task is planned for, or `null`.
             * @example next
             */
            target_release: string | null;
            /** @description The published version that contains the task. It never changes once set. */
            released_in: (string & components["schemas"]["Version"]) | null;
            /** Format: date-time */
            updated_at: string;
            /** @description The tasks this task depends on, by number. Empty without dependencies. */
            blocked_by: components["schemas"]["TaskDependency"][];
            /**
             * @description How often the task was reported. 1 plus the number of different tasks that reported it again.
             * @example 1
             */
            report_count: number;
        };
        /**
         * @description One task of a dependency. The task that depends on it starts by itself
         *     when it is `done`.
         */
        TaskDependency: {
            /** Format: uuid */
            id: string;
            /** @example 41 */
            number: number;
            /** Format: uuid */
            project_id: string;
            title: string;
            state: components["schemas"]["TaskState"];
            /** Format: uri */
            pull_request_url: string | null;
            /** @description Who made the link. `agent` is a proposal of an agent, which holds like every link. */
            created_by: components["schemas"]["TaskCreator"];
            /** @description A person started the task anyway. The link holds nothing. */
            waived: boolean;
        };
        TaskDependencyIds: string[];
        Task: components["schemas"]["TaskSummary"] & {
            /** @description How urgent the item of the task is. `null` while the task is in neither list. */
            attention_level: (string & components["schemas"]["NotificationLevel"]) | null;
            /** @description Whether the task waits only for runners that are paused or outside their hours. It goes on when one of them is enabled again or its hours begin. */
            waits_for_paused_runner: boolean;
            /** @description Why the last pass of the scheduler found no run for the task, with the values of the table "What is recorded" in the scheduler documentation, such as `no_slot`. Set only while the task is `active` and `waiting` and a reason is recorded. */
            waiting_reason?: string | null;
            /** @description Whether the task waits with `no_slot` for the runner it is bound to and does not move to another one, because its last started run did not succeed. */
            waits_with_unpushed_work: boolean;
            /** @description Why the runner did not start the last run, while the task stays with it because it gives its agents no read access. Set only while the task is `active` and `waiting`, the runner takes work and no run of the task ever started. Such a task can be moved with `rebind`. */
            kept_on_runner_reason?: string | null;
            /** @description The description cannot change, because the task stands on a step only a person approves. */
            description_locked: boolean;
            /** @description Why the task was canceled, when a person said so or Triage closed it as a duplicate. */
            cancel_reason?: (string & components["schemas"]["CancelReason"]) | null;
            /**
             * Format: uuid
             * @description The workflow the task walks. It is the one of the revision in `workflow_revision`.
             */
            workflow_id: string;
            /**
             * @description The revision the task is pinned to since its first run started. While it is not pinned, the newest
             *     revision of the workflow it named when it was created, else of the workflow of its project.
             * @example 2
             */
            workflow_revision: number;
            /**
             * @description The runners that are not ready and that this task waits for. A
             *     bound task lists its runner, an unbound one the runners
             *     its project allows that take work. Empty unless the task is `active` and
             *     `waiting`.
             */
            runners_not_ready: components["schemas"]["TaskRunnerNotReady"][];
            /** @description The original of a task that was closed as a duplicate. */
            duplicate_of?: components["schemas"]["TaskReference"] | null;
            /** @description The tasks that reported this task again, newest first. */
            reports: components["schemas"]["TaskReporter"][];
            /** @description The tasks that depend on this task, by number. */
            blocking: components["schemas"]["TaskDependency"][];
            /**
             * @description The open tasks behind the direct dependencies, nearest first, at
             *     most 50.
             */
            blocked_by_indirect: components["schemas"]["TaskDependency"][];
            /** @description Markdown. A plan step replaces it with the plan. */
            description: string;
            /** @description The checks that failed and run again now. `null` when no repeat runs. */
            repeating_checks?: string[] | null;
            /**
             * @description The branch is unique in the project. Without an explicit name it starts
             *     as `windkraft/<task number>`. If still temporary, the server derives a
             *     name from the title before a push-enabled run or on startup for idle,
             *     unpushed tasks. Editing the title leaves an assigned name unchanged.
             * @example feat/cursor-pagination
             */
            branch: string;
            /** @description The branch reached the remote. The name cannot change any more. */
            branch_pushed: boolean;
            /** @description The name of the runner of `runner_id`, also when that runner is deleted. */
            runner_name?: string | null;
            ask_level: components["schemas"]["AskLevel"];
            /** @description Where the task enters the workflow. `null` is the first step. */
            entry_step_key?: (string & components["schemas"]["StepKey"]) | null;
            /** Format: date-time */
            step_entered_at?: string | null;
            /** Format: uri */
            pull_request_url?: string | null;
            /**
             * Format: uri
             * @description The address of the task in the web app. It has no language, because the app
             *     opens it in the language of the reader. Missing when the server knows no
             *     address of the web app.
             * @example https://windkraft.example.com/tasks/01900000-0000-7000-8000-000000000042
             */
            web_url?: string;
            attention_detail?: string | null;
            /**
             * Format: date-time
             * @description The check of this step waits for the API limit of GitHub until this time.
             */
            check_limited_until?: string | null;
            /**
             * Format: date-time
             * @description Set while the merge of the task is held because the default branch is red.
             */
            merge_held_since?: string | null;
            pending_request?: components["schemas"]["HumanRequest"] | null;
            /** @description The actions valid now. */
            actions: components["schemas"]["TaskAction"][];
            /**
             * Format: uuid
             * @description The task whose agent step created this one.
             */
            parent_task_id?: string | null;
            /** @description The limits of this task. `null` values use the default of the settings. */
            limits?: components["schemas"]["TaskLimits"];
            limits_effective?: components["schemas"]["TaskLimitsEffective"];
            /**
             * @description An open task of the project with a similar title. Only the
             *     answer of `createTask` sets it. The task is created either way.
             */
            likely_duplicate?: components["schemas"]["SimilarTask"];
            /** Format: date-time */
            created_at: string;
            handover: components["schemas"]["TaskHandover"];
        };
        /**
         * @description Who is responsible for the task and where it stands. Every field is
         *     present, and `null` when there is nothing to say.
         */
        TaskHandover: {
            /**
             * Format: uuid
             * @description The responsible runner, `runner_id` of the task. Its name is `runner_name` of the task.
             */
            runner_id: string | null;
            /**
             * Format: int64
             * @description The number of the current responsibility for the task. It grows when the task moves to another runner.
             */
            lease: number | null;
            /**
             * @description The step of the succeeded run of the task that ended last. Failed,
             *     stopped and lost runs finished no step, opinion runs do not count,
             *     and check and person steps have no runs.
             */
            last_step: components["schemas"]["TaskHandoverStep"] | null;
            /**
             * @description The commit of the task branch on the remote, as the runner last saw
             *     it when a run ended. `null` while `branch_pushed` is `false`, and
             *     for runs of older runners. The merge check may rebase and push the
             *     branch afterwards: the value then stays at the commit of the last
             *     run until another run ends.
             * @example 3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b
             */
            pushed_commit: string | null;
            /** @description The total of `GET /tasks/{task_id}/usage`, opinion rounds included. `null` while no run ended. */
            usage: components["schemas"]["UsageSums"] | null;
            /**
             * Format: uri
             * @description The same as `pull_request_url` of the task.
             */
            pull_request_url: string | null;
            /**
             * Format: uri
             * @description The release that holds the task. Nothing sets it yet.
             */
            release_url: string | null;
            /**
             * Format: uri
             * @description The deployment of the task. Nothing sets it yet.
             */
            deployment_url: string | null;
            /** @description What the run of `last_step` took its rules from. `null` without such a run. */
            rules: components["schemas"]["TaskHandoverRules"] | null;
        };
        TaskHandoverStep: {
            key: components["schemas"]["StepKey"];
            /** @example Implement */
            name: string;
            /** Format: date-time */
            finished_at: string;
        };
        /** @description The rules a run took, as `Run` names them. */
        TaskHandoverRules: {
            /** Format: uuid */
            workflow_id: string | null;
            /** @example 3 */
            workflow_revision: number | null;
            /**
             * @description The version of the server that wrote the brief.
             * @example 0.9.0
             */
            release: string | null;
            /** @description The SHA-256 of the rules and the instruction in the brief. */
            rules_hash: string | null;
        };
        /** @description A task as another task links to it. */
        TaskReference: {
            /** Format: uuid */
            id: string;
            /** @example 42 */
            number: number;
            /** Format: uuid */
            project_id: string;
            title: string;
            state: components["schemas"]["TaskState"];
        };
        /** @description One task that reported another one again. */
        TaskReporter: {
            task: components["schemas"]["TaskReference"];
            /** @description The task was closed as a duplicate. */
            duplicate: boolean;
            /** Format: date-time */
            created_at: string;
        };
        /** @description A task with a similar title. */
        SimilarTask: {
            /** Format: uuid */
            id: string;
            /** @example 42 */
            number: number;
            /** Format: uuid */
            project_id: string;
            title: string;
            state: components["schemas"]["TaskState"];
            step_key?: (string & components["schemas"]["StepKey"]) | null;
            /** Format: uri */
            pull_request_url?: string | null;
        };
        SimilarTaskList: {
            items: components["schemas"]["SimilarTask"][];
        };
        TaskCreate: {
            /** Format: uuid */
            project_id: string;
            title: string;
            /** @default  */
            description: string;
            priority?: components["schemas"]["Priority"];
            /** @description Absent takes the `default_ask_level` of the project. */
            ask_level?: components["schemas"]["AskLevel"];
            branch?: components["schemas"]["TaskBranch"];
            /**
             * Format: uuid
             * @description The workflow the task walks, any workflow that is not deleted. Absent
             *     or `null`, the task follows the workflow of its project.
             */
            workflow_id?: string | null;
            /** @description Must name a queue step. `null` is the first step. Only for a task of a person, every other task enters at the first step. */
            entry_step_key?: (string & components["schemas"]["StepKey"]) | null;
            /**
             * @description The release the task is planned for.
             * @example next
             */
            target_release?: string | null;
            /**
             * @default new
             * @enum {string}
             */
            state: "new" | "backlog";
            /**
             * @description The tasks this task depends on. A canceled or unknown task and a
             *     cycle are refused.
             */
            blocked_by?: components["schemas"]["TaskDependencyIds"];
            /**
             * Format: uuid
             * @description The task this one was made from, such as the concept of a build task. It does not change
             *     where the task enters its workflow.
             */
            parent_task_id?: string | null;
        };
        TaskUpdate: {
            title?: string;
            description?: string;
            priority?: components["schemas"]["Priority"];
            ask_level?: components["schemas"]["AskLevel"];
            branch?: components["schemas"]["TaskBranch"];
            /** @description Replaces the limits of the task. Absent keeps them. */
            limits?: components["schemas"]["TaskLimits"];
            /**
             * @description Replaces the dependencies of the task. Absent keeps them. A link
             *     that stays keeps its author and its waiver.
             */
            blocked_by?: components["schemas"]["TaskDependencyIds"];
        };
        /**
         * @description The branch of the task, `<type>/<slug>`. The type is one of `feat`, `fix`,
         *     `chore`, `docs`, `refactor`, `test`, `ci`, `build`, `perf`, `style` and `revert`.
         *     The slug has lower case letters, digits and single hyphens. It must not be
         *     the default branch of the project, and no other task of the project has it.
         *     A clash is a `409`, and so is a change after the branch was pushed or while a
         *     run is active, push confirmation is pending or a pull request exists.
         *     Omit on create for a temporary name. Omit on update to keep the name.
         * @example feat/cursor-pagination
         */
        TaskBranch: string;
        TaskMove: {
            step_key: components["schemas"]["StepKey"];
        };
        TaskRebind: {
            /**
             * Format: uuid
             * @description The new runner. `null` lets the scheduler choose.
             */
            runner_id?: string | null;
        };
        TaskList: {
            items: components["schemas"]["TaskSummary"][];
            next_cursor: string | null;
            /**
             * @description The matches of `q` that the filters leave out. Only with `q`, and
             *     only on the first page.
             * @example 3
             */
            hidden_matches?: number;
        };
        /**
         * @description A version `X.Y.Z`, without a leading `v` and without leading zeros.
         * @example 0.9.0
         */
        Version: string;
        /**
         * @description `next`, or a version `X.Y.Z`.
         * @example next
         */
        TargetRelease: string;
        SetTargetRelease: {
            task_ids: string[];
            /**
             * @description `null` takes the tasks out of their release.
             * @example next
             */
            target_release: string | null;
        };
        TargetReleaseResult: {
            items: components["schemas"]["TaskSummary"][];
        };
        PublishRelease: {
            /**
             * Format: date-time
             * @description When the version was published. Absent is now.
             */
            published_at?: string;
        };
        /**
         * @description The tasks of a release by group. In a published release `done` are the
         *     tasks it contains, and everything else needs a decision.
         */
        ReleaseCounts: {
            done: number;
            /** @description Only in a published release. Finished, but not contained in it. */
            late: number;
            running: number;
            waiting: number;
            not_started: number;
        };
        Release: {
            release: components["schemas"]["TargetRelease"];
            /** Format: date-time */
            published_at: string | null;
            counts: components["schemas"]["ReleaseCounts"];
        };
        ReleaseList: {
            items: components["schemas"]["Release"][];
            next_cursor: string | null;
        };
        ProjectRelease: components["schemas"]["Release"] & {
            /** Format: uuid */
            project_id: string;
            project_name: string;
        };
        ProjectReleaseList: {
            items: components["schemas"]["ProjectRelease"][];
            next_cursor: string | null;
        };
        /** @description The first 50 tasks of each group, by priority. */
        ReleaseGroups: {
            done: components["schemas"]["TaskSummary"][];
            late: components["schemas"]["TaskSummary"][];
            running: components["schemas"]["TaskSummary"][];
            waiting: components["schemas"]["TaskSummary"][];
            not_started: components["schemas"]["TaskSummary"][];
        };
        ReleaseDetail: components["schemas"]["Release"] & {
            groups: components["schemas"]["ReleaseGroups"];
            /** @description The newest move of each task that was taken out of this release, newest first. */
            moved_out: components["schemas"]["MovedOutTask"][];
            tag_check: components["schemas"]["ReleaseTagCheck"];
        };
        MovedOutTask: {
            /** @description The task as it is now, with its target release of now. */
            task: components["schemas"]["TaskSummary"];
            /** Format: date-time */
            moved_at: string;
            moved_by: components["schemas"]["TaskHoldAuthor"];
            /** @description Why it was moved. Only a move of the orchestrator has one. */
            reason?: string;
        };
        /**
         * @description `none`: not checked, also every version that is not published.
         *     `pending`: a check is asked for. `done`: the result is there. `failed`:
         *     the release is not checked, `reason` says why.
         * @enum {string}
         */
        ReleaseTagCheckState: "none" | "pending" | "done" | "failed";
        /**
         * @description Why the whole check failed. `not_installed`: the GitHub App is not
         *     installed on the repository. `no_permission`: it lacks Pull requests:
         *     read. `no_tag`: the version has no version tag. `too_large`: the check
         *     needs more requests than one check may make. `unreadable`: GitHub could
         *     not be read.
         * @enum {string|null}
         */
        ReleaseTagCheckFailure: "not_installed" | "no_permission" | "no_tag" | "too_large" | "unreadable" | null;
        /**
         * @description Why one task is not checked. `no_pull_request`, `other_repository`: its
         *     pull request is of another repository than the project's. `not_merged`.
         *     `unreadable`: GitHub does not know the pull request or its commit, or
         *     names no merge commit for the merged pull request.
         * @enum {string}
         */
        ReleaseTagSkipReason: "no_pull_request" | "other_repository" | "not_merged" | "unreadable";
        /**
         * @description The comparison of the assignment with the version tags, `X.Y.Z` or
         *     `vX.Y.Z`. A task differs when it is released in this version and the
         *     lowest version tag that contains its merge commit is another or none, or
         *     when it is finished, planned for this version, released in none, and
         *     that tag is this version or lower. Fixes that were cherry-picked are not
         *     found. Counts and lists are filled in the state `done` only.
         */
        ReleaseTagCheck: {
            /** @description The server has the GitHub App that the check needs. */
            available: boolean;
            state: components["schemas"]["ReleaseTagCheckState"];
            reason: components["schemas"]["ReleaseTagCheckFailure"];
            /** Format: date-time */
            checked_at: string | null;
            counts: {
                matching: number;
                different: number;
                not_checked: number;
            };
            /** @description The first 50 tasks that differ, by number. */
            differences: components["schemas"]["ReleaseTagDifference"][];
            /** @description The first 50 tasks that were not checked, by number. */
            not_checked: components["schemas"]["ReleaseTagSkipped"][];
        };
        ReleaseTagDifference: {
            /** Format: uuid */
            task_id: string;
            /** Format: int64 */
            number: number;
            title: string;
            /** @description The version Windkraft assigned. */
            released_in: string | null;
            /** @description The lowest version tag that contains the task, null for none. */
            tag_version: string | null;
        };
        ReleaseTagSkipped: {
            /** Format: uuid */
            task_id: string;
            /** Format: int64 */
            number: number;
            title: string;
            reason: components["schemas"]["ReleaseTagSkipReason"];
        };
        /**
         * @description `running`, `done`, `failed` or `canceled`. A round fails with fewer than 2 answers or without a summary.
         *     It is canceled when a person takes back the action of the orchestrator that started it, when a new text
         *     replaces it or, for a round of an approval, when the request it was for ends.
         * @enum {string}
         */
        OpinionRoundState: "running" | "done" | "failed" | "canceled";
        /**
         * @description `opinions`: every model answers alone. `summary`: one run sums the answers up. `reactions`: every model
         *     that answered reacts to the disputed points. `recommendation`: one run writes the recommendation again.
         *     A finished round keeps the last stage it reached.
         * @enum {string}
         */
        OpinionStage: "opinions" | "summary" | "reactions" | "recommendation";
        /**
         * @description The state of one run of a round. `pending`: it waits for a runner. `left_out`: the round goes on
         *     without it, `left_out` says why. `canceled`: the round was canceled before the run ended.
         * @enum {string}
         */
        OpinionRunState: "pending" | "running" | "succeeded" | "failed" | "left_out" | "canceled";
        /**
         * @description Why a model has no run. `limit`: its accounts are at a limit, spent their budget or are below their
         *     reserve. `no_account`: no runner of the project has an account that may run it. `no_runner`: it
         *     waited for 2 hours. `runner_paused`: it waited for 2 hours, and only a runner that is paused or outside its hours has an account
         *     that could run it. `failed`: the run failed. `stopped`: a person stopped the run.
         *     `repository_not_allowed`: an account may run it, and no runner that has one may take a run about the
         *     repository of the project: it is not on the list of the runner, or the runner is older and does not
         *     report its list.
         * @enum {string}
         */
        OpinionLeftOut: "limit" | "no_account" | "no_runner" | "runner_paused" | "failed" | "stopped" | "repository_not_allowed";
        /** @enum {string} */
        OpinionReactionKind: "agree" | "disagree" | "open";
        OpinionRoundRequest: {
            /** @description The models of this round, all different. Without it, the setting `opinion_runs`. */
            models?: components["schemas"]["RunChoice"][];
        };
        OpinionPosition: {
            /** @description The number of the opinion. */
            number: number;
            /** @description What that opinion says on the point. Markdown. */
            position: string;
            /** @description The reaction of the model in round 2. `null`: it did not react. */
            reaction: components["schemas"]["OpinionReactionKind"] | null;
            /** @description The reason of the reaction. Markdown. */
            reason: string | null;
        };
        OpinionDisputedPoint: {
            id: string;
            /** @description One statement a model agrees or disagrees with. Markdown. */
            statement: string;
            positions: components["schemas"]["OpinionPosition"][];
        };
        /** @description The run in which a model reacts to the disputed points. */
        OpinionReactionRun: {
            state: components["schemas"]["OpinionRunState"];
            left_out: components["schemas"]["OpinionLeftOut"] | null;
            /** @description Why the reaction is missing. */
            detail: string | null;
        };
        /** @description One model of a round. */
        Opinion: {
            number: number;
            run: components["schemas"]["RunChoice"];
            /** @description The state of the opinion. */
            state: components["schemas"]["OpinionRunState"];
            left_out: components["schemas"]["OpinionLeftOut"] | null;
            /** @description Why the opinion is missing. */
            detail: string | null;
            /** @description `null` while the model has nothing to react to. */
            reaction_run: components["schemas"]["OpinionReactionRun"] | null;
            /** @description The opinion. Markdown written by an agent. */
            text: string | null;
            /**
             * Format: uuid
             * @description The session of the latest run of the model.
             */
            session_id: string | null;
            /**
             * Format: double
             * @description The estimated cost of the opinion and the reaction. `null`: neither run has a cost, because the agent reported none and Windkraft has no price or no tokens to estimate one.
             */
            cost_usd: number | null;
        };
        /** @description The summary of a round, or the recommendation after round 2. */
        OpinionStrongRun: {
            /** @enum {string} */
            kind: "summary" | "recommendation";
            state: components["schemas"]["OpinionRunState"];
            left_out: components["schemas"]["OpinionLeftOut"] | null;
            detail: string | null;
            /** Format: uuid */
            session_id: string | null;
            /** Format: double */
            cost_usd: number | null;
        };
        OpinionRound: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            task_id: string;
            state: components["schemas"]["OpinionRoundState"];
            stage: components["schemas"]["OpinionStage"];
            /** @description The person who asked. `null`: no person, `by_orchestrator` or `for_approval` says why. */
            requested_by: components["schemas"]["User"] | null;
            /** @description The orchestrator asked for the round. */
            by_orchestrator: boolean;
            /** @description The round started by itself, for a text that only a signed-in person approves. */
            for_approval: boolean;
            /** @description Empty before the summary. */
            disputed: components["schemas"]["OpinionDisputedPoint"][];
            /**
             * @description What every model that answered said, as the summary lists it, and every disputed point that all of
             *     them reacted to with `agree`.
             */
            agreed: string[];
            /** @description Markdown written by an agent. */
            recommendation: string | null;
            /** @description The decision to take. Markdown written by an agent. */
            decision: string | null;
            opinions: components["schemas"]["Opinion"][];
            summary_runs: components["schemas"]["OpinionStrongRun"][];
            /**
             * Format: double
             * @description The estimated cost of all runs of the round that have one, as the agent reported it or Windkraft estimated it. `null`: none has.
             */
            cost_usd: number | null;
            /** @description Why the round failed. On a `done` round: why the recommendation of the summary stands. */
            failure_detail: string | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            finished_at: string | null;
        };
        OpinionRoundList: {
            items: components["schemas"]["OpinionRound"][];
            next_cursor: string | null;
        };
        /**
         * @description `waiting`: no run yet, or another run follows. `running`: the run is alive. `done`: the report is
         *     stored. `failed`: see `failure_detail`.
         * @enum {string}
         */
        UsageReviewState: "waiting" | "running" | "done" | "failed";
        /**
         * @description What a proposal changes.
         * @enum {string}
         */
        UsageReviewProposalKind: "skill_rule" | "skip_step" | "model" | "check" | "other";
        /** @description One account or task with the most tokens of a signal. */
        UsageReviewShare: {
            /** @description The account or the title of the task. */
            name?: string;
            /** Format: uuid */
            task_id?: string;
            /** Format: int64 */
            task_number?: number;
            /** Format: int64 */
            tokens: number;
        };
        UsageReviewRejected: {
            /** Format: int64 */
            duplicate: number;
            /** Format: int64 */
            not_wanted: number;
            /** Format: int64 */
            not_recorded: number;
        };
        /**
         * @description One row of the input of a review. `id` says what it is: `totals`, `account:<name>`, `step:<key>`,
         *     `project:<id>`, `task:<number>`, the signals `failed:<reason>`, `after_failure:<step>`,
         *     `another_round:<step>`, `blocked:<step>`, `canceled:<reason>` and `visit_limit`, the counts
         *     `returns:<reason>`, `check:<name>` and `filed_by_agents`, the plugin sets `plugins:<n>`,
         *     `plugins:none` and `plugins:unknown`, and the skills `skill:<name>`, `skills:none` and
         *     `skills:unknown`. The tokens of a skill row are those of the whole runs that used the skill, and one
         *     run can be in several skill rows. A field that does not apply is absent.
         *     One run can be in several signals, so signals do not add up.
         */
        UsageReviewRow: {
            id: string;
            /** @description The name of the account, step, project or check, or the title of the task. At most 80 characters. */
            name?: string;
            /** @description Of a task. */
            state?: components["schemas"]["TaskState"];
            /** Format: uuid */
            task_id?: string;
            /** Format: int64 */
            task_number?: number;
            /** Format: int64 */
            runs?: number;
            /**
             * Format: int64
             * @description Of the totals.
             */
            runs_without_usage?: number;
            /** Format: int64 */
            input_tokens?: number;
            /** Format: int64 */
            output_tokens?: number;
            /** Format: int64 */
            cache_read_tokens?: number;
            /** Format: int64 */
            cache_creation_tokens?: number;
            /**
             * Format: int64
             * @description The sum of the four token kinds.
             */
            total_tokens?: number;
            /**
             * Format: double
             * @description An estimate at list price, only of the requests that have a cost.
             */
            cost_usd?: number;
            /**
             * Format: int64
             * @description Of the totals.
             */
            requests?: number;
            /**
             * Format: int64
             * @description Of the totals: the requests that have a cost.
             */
            costed_requests?: number;
            /** Format: double */
            run_seconds?: number;
            /**
             * Format: int64
             * @description Of a step: the tasks that ran on it.
             */
            tasks?: number;
            /** Format: int64 */
            tokens_per_task?: number;
            /**
             * Format: int64
             * @description Of a step: the runs with a known size of the brief.
             */
            brief_runs?: number;
            /**
             * Format: int64
             * @description Of a step.
             */
            average_brief_bytes?: number;
            /**
             * Format: int64
             * @description Of a step.
             */
            largest_brief_bytes?: number;
            /** @description Of a plugin set: at most 10 plugin ids, without versions, each at most 80 characters. */
            plugins?: string[];
            /**
             * Format: int64
             * @description Of a plugin set: the plugins beyond those in `plugins`.
             */
            further_plugins?: number;
            /**
             * Format: int64
             * @description Of a plugin set or a skill row.
             */
            tokens_per_run?: number;
            /** @description Of a task: 1 plus its returns. */
            rounds?: number;
            /** Format: int64 */
            merged_pull_requests?: number;
            /**
             * Format: int64
             * @description Period tokens divided by the period merge count.
             */
            tokens_per_merged_pull_request?: number;
            /**
             * Format: int64
             * @description Of the totals and a project: the merged tasks with line counts, see `UsageMergedChanges`. Absent in a review stored before the lines were counted, as the four fields after it.
             */
            merged_tasks_with_lines?: number;
            /**
             * Format: int64
             * @description Added lines of those tasks. Absent without such a task.
             */
            lines_added?: number;
            /**
             * Format: int64
             * @description Removed lines of those tasks. Absent without such a task.
             */
            lines_removed?: number;
            /**
             * Format: int64
             * @description The tokens of all runs of those tasks, also before the range. Absent without such a task.
             */
            tokens_of_merged_tasks?: number;
            /**
             * Format: int64
             * @description `tokens_of_merged_tasks` divided by the added and removed lines. Absent without a changed line.
             */
            tokens_per_changed_line?: number;
            /**
             * Format: double
             * @description Of a signal: its tokens of all tokens, 0 to 1.
             */
            share?: number;
            top_accounts?: components["schemas"]["UsageReviewShare"][];
            top_tasks?: components["schemas"]["UsageReviewShare"][];
            /**
             * Format: int64
             * @description Of returns, of red checks and of the tasks filed by agents.
             */
            count?: number;
            /**
             * Format: int64
             * @description Of a check.
             */
            passed_on_repeat?: number;
            /**
             * Format: int64
             * @description Of the tasks filed by agents.
             */
            done?: number;
            /**
             * Format: int64
             * @description Of the tasks filed by agents.
             */
            backlog?: number;
            rejected?: components["schemas"]["UsageReviewRejected"];
        };
        UsageSummary: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** Format: date-time */
            previous_from: string;
            tasks: components["schemas"]["OutcomeUsage"];
            merges: components["schemas"]["OutcomeUsage"];
            /** Format: int64 */
            unidentified: number;
            /** Format: int64 */
            runs: number;
            reading: components["schemas"]["ReadingGroup"][];
            inventory: components["schemas"]["InventoryCount"][];
            largest: components["schemas"]["LargeOutput"][];
            notices: components["schemas"]["UsageNotice"][];
        };
        OutcomeUsage: {
            current: components["schemas"]["OutcomeCost"];
            previous: components["schemas"]["OutcomeCost"];
            /** Format: double */
            change_percent: number | null;
        };
        OutcomeCost: {
            /** Format: int64 */
            eligible: number;
            /** Format: int64 */
            measured: number;
            /** Format: int64 */
            input: number;
            /** Format: int64 */
            cache_read: number;
            /** Format: int64 */
            cache_write: number;
            /** Format: int64 */
            output: number;
            /** Format: double */
            average: number | null;
        };
        ReadingGroup: {
            group: string;
            /** Format: int64 */
            runs: number;
            /** Format: int64 */
            commands: number;
            /** Format: int64 */
            measured: number;
            /** Format: int64 */
            bytes: number;
            /** Format: int64 */
            largest: number;
            /** Format: int64 */
            partial: number;
        };
        InventoryCount: {
            kind: string;
            status: string;
            name: string;
            /** Format: int64 */
            runs: number;
        };
        LargeOutput: {
            /** Format: uuid */
            run_id: string;
            /** Format: uuid */
            session_id: string;
            group: string;
            /** Format: int64 */
            bytes: number;
        };
        UsageNotice: {
            cause: string;
            provider: string;
            workflow: string;
            step: string;
            name: string;
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** Format: date-time */
            previous_from: string;
            /** Format: double */
            current: number;
            /** Format: double */
            previous: number | null;
            /** Format: int64 */
            samples: number;
            /** Format: int64 */
            previous_samples: number;
            /** Format: int64 */
            affected: number;
        };
        /**
         * @description The input of a review, at most 60,000 bytes: aggregated numbers and names, never a transcript, a
         *     comment or a description of a task.
         */
        UsageReviewNumbers: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            summary?: components["schemas"]["UsageSummary"];
            totals: components["schemas"]["UsageReviewRow"];
            /** @description The 10 with the most tokens. */
            accounts: components["schemas"]["UsageReviewRow"][];
            /** @description The 15 with the most tokens. */
            steps: components["schemas"]["UsageReviewRow"][];
            /** @description The 10 with the most tokens. */
            projects: components["schemas"]["UsageReviewRow"][];
            /** @description The 5 plugin sets with the most tokens, then the runs with none and with unknown plugins. Absent in an older review. */
            plugins?: components["schemas"]["UsageReviewRow"][];
            /** @description The 15 skills with the most tokens, then the runs that used none and those where it is unknown. Absent in an older review. When the input is too large without signals, the skills and then the plugin sets with the fewest tokens are left out. */
            skills?: components["schemas"]["UsageReviewRow"][];
            /** @description The 10 with the most tokens. */
            tasks: components["schemas"]["UsageReviewRow"][];
            /** @description The 30 with the most tokens. */
            signals: components["schemas"]["UsageReviewRow"][];
            /** @description Numbers without tokens. */
            counts: components["schemas"]["UsageReviewRow"][];
            /** @description How many signals were left out to stay within the bounds. */
            missing_signals: number;
            person_wait?: components["schemas"]["UsageReviewPersonWait"];
        };
        /**
         * @description How long the tasks done in the range waited for an answer or an approval of a person, with all their
         *     waits, also those before the range. Time where the orchestrator had to act does not count. Absent in a
         *     review from before Windkraft counted it.
         */
        UsageReviewPersonWait: {
            /**
             * Format: double
             * @description Sum over the done tasks with a known wait. `null` when there are done tasks and none is known.
             */
            seconds: number | null;
            /**
             * Format: int64
             * @description Tasks done in the range.
             */
            done_tasks: number;
            /**
             * Format: int64
             * @description Those of them whose waits are not recorded in full.
             */
            unknown_tasks: number;
            /** @description The 10 done tasks with the longest known wait above 0, longest first. */
            tasks: components["schemas"]["UsageReviewTaskWait"][];
        };
        UsageReviewTaskWait: {
            /** Format: uuid */
            task_id: string;
            /** Format: int64 */
            task_number: number;
            /** @description The title of the task. */
            name: string;
            /** Format: double */
            seconds: number;
        };
        UsageReviewProposal: {
            kind: components["schemas"]["UsageReviewProposalKind"];
            title: string;
            text: string;
        };
        UsageReviewTaskRef: {
            /** Format: uuid */
            id: string;
            /** Format: int64 */
            number: number;
            title: string;
            state: components["schemas"]["TaskState"];
        };
        UsageReviewFinding: {
            /** @description 1 to 5, the largest waste first. */
            number: number;
            /** @description The rows of the input the finding is about. The first one is the main one. */
            refs: components["schemas"]["UsageReviewRow"][];
            title: string;
            cause: string;
            proposal: components["schemas"]["UsageReviewProposal"];
            /** @description The task a person made of the proposal. */
            task: components["schemas"]["UsageReviewTaskRef"] | null;
        };
        /** @description What the runs of the review itself used, repeats included. */
        UsageReviewUsage: {
            /** Format: int64 */
            runs: number;
            /** Format: int64 */
            runs_without_usage: number;
            /** Format: int64 */
            requests: number;
            /** Format: int64 */
            costed_requests: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_creation_tokens: number;
            /** Format: double */
            cost_usd: number;
        };
        UsageReview: {
            /** Format: uuid */
            id: string;
            state: components["schemas"]["UsageReviewState"];
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /**
             * Format: date-time
             * @description The due time of a weekly review, `null` for a requested one.
             */
            scheduled_for: string | null;
            /** @description The login of the person who asked, `null` for a weekly review. */
            requested_by: string | null;
            /** @description What the agent said about its report. */
            comment: string | null;
            findings: components["schemas"]["UsageReviewFinding"][];
            usage: components["schemas"]["UsageReviewUsage"];
            /**
             * Format: uuid
             * @description The newest session of the review.
             */
            session_id: string | null;
            /** @description Why the review failed, or why its last run did. */
            failure_detail: string | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            finished_at: string | null;
            /** @description Only of `getUsageReview`, and absent until the review got its first slot. */
            numbers?: components["schemas"]["UsageReviewNumbers"];
        };
        UsageReviewList: {
            items: components["schemas"]["UsageReview"][];
            next_cursor: string | null;
        };
        UsageReviewRequest: {
            /** Format: date-time */
            from?: string;
            /** Format: date-time */
            to?: string;
        };
        UsageReviewTaskRequest: {
            /** Format: uuid */
            project_id: string;
            /** @description Without it, the title of the proposal. */
            title?: string;
            priority?: components["schemas"]["Priority"];
            /**
             * @description `new`, the default, starts the task like one from "New task". `backlog` parks it.
             * @enum {string}
             */
            state?: "backlog" | "new";
        };
        UsageReviewSettings: {
            /** @description Whether Windkraft reviews its usage every Monday at 06:00 UTC. */
            weekly: boolean;
            /** @description What a review runs on. `null`: the default run choice of the installation, else any account. */
            run?: components["schemas"]["RunChoice"] | null;
        };
        /** @description What the agent of a usage review writes at the end. */
        UsageReviewResult: {
            /** @enum {string} */
            outcome: "report" | "blocked";
            /** @description About the report. For `blocked` it is the reason. */
            comment: string;
            findings?: components["schemas"]["UsageReviewResultFinding"][];
        };
        UsageReviewResultFinding: {
            refs: string[];
            title: string;
            cause: string;
            proposal: components["schemas"]["UsageReviewProposal"];
        };
        /** @description What the agent of an opinion writes at the end. The opinion is the comment. */
        OpinionResult: {
            /** @enum {string} */
            outcome: "opinion" | "blocked";
            /** @description Markdown. The opinion. For `blocked` it is the reason. */
            comment: string;
        };
        /**
         * @description What the agent of the summary writes at the end. `summary` needs every field. The server checks that an
         *     agreed point names every opinion, that a disputed point has one position for every opinion and that the
         *     IDs of the points are unique.
         */
        OpinionSummaryResult: {
            /** @enum {string} */
            outcome: "summary" | "blocked";
            comment: string;
            agreed?: {
                statement: string;
                /** @description The numbers of the opinions that said it. */
                opinions: number[];
            }[];
            disputed?: {
                id: string;
                statement: string;
                positions: {
                    number: number;
                    position: string;
                }[];
            }[];
            recommendation?: string;
            decision?: string;
        };
        /** @description What the agent of a reaction writes at the end. `reactions` answers every point once. */
        OpinionReactionResult: {
            /** @enum {string} */
            outcome: "reactions" | "blocked";
            comment: string;
            reactions?: {
                id: string;
                reaction: components["schemas"]["OpinionReactionKind"];
                reason: string;
            }[];
        };
        /** @description What the agent of the recommendation after round 2 writes at the end. */
        OpinionRecommendationResult: {
            /** @enum {string} */
            outcome: "recommendation" | "blocked";
            comment: string;
            recommendation?: string;
            decision?: string;
        };
        /**
         * @description `comment`: written by a person. `result`: the comment of an agent step
         *     or a check, with its outcome. `response`: the answer of a person on a
         *     human step, with its outcome. `system`: a note of the server, for
         *     example a failed run.
         * @enum {string}
         */
        CommentKind: "comment" | "result" | "response" | "system";
        /** @description A system comment with code `pre_review_return` records both tips and the automatic findings without a run or outcome. */
        Comment: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            task_id: string;
            kind: components["schemas"]["CommentKind"];
            /** @description The orchestrator wrote the comment or gave the answer. Then `user` is `null`. */
            by_orchestrator: boolean;
            /** @description The person, for `comment` and `response`. */
            user?: components["schemas"]["User"] | null;
            step_key?: (string & components["schemas"]["StepKey"]) | null;
            /** @example Review */
            step_name?: string | null;
            /** @example changes_requested */
            outcome?: string | null;
            /** Format: uuid */
            run_id?: string | null;
            /**
             * @description The stable code of a `system` comment, for example `run_repeated` or
             *     `needs_attention.run_failed` or `secret_caught`. The web app translates it and shows `body`
             *     as the detail. `null` for every other kind.
             */
            code?: string | null;
            /** @description Markdown. */
            body: string;
            /** Format: date-time */
            created_at: string;
        };
        CommentCreate: {
            body: string;
        };
        CommentList: {
            items: components["schemas"]["Comment"][];
            next_cursor: string | null;
        };
        /**
         * @description `human_step`: read the task for its `pending_request`.
         *     `needs_attention`: see `task.attention_reason`.
         *     `proposal`: the orchestrator proposes an action, see `proposal`.
         *     `secret_caught`: a runner caught a secret; see `secret`.
         * @enum {string}
         */
        InboxReason: "human_step" | "needs_attention" | "proposal" | "secret_caught";
        /**
         * @description Why a notification was sent. `human_step`, `needs_attention` and
         *     `secret_caught` are the reasons of `InboxReason`. `done`: the task is done.
         *     `runner_not_ready`: a runner cannot prepare runs. It is about no task.
         *     `runner_disconnected`: a runner that takes work has had no connection
         *     for 10 minutes. It is about no task.
         *     `secret_caught`: a runner found a secret in a run; see `secret`.
         *     `proposal`: the orchestrator proposes an action. It may be about no task.
         *     `grouped`: one push that stands for several notifications, see `count`.
         *     `default_branch_red`: the merges of a project are held; the task is the
         *     repair task. `orchestrator_not_reacting`: the orchestrator does not react
         *     and its items went to a person; see `orchestrator`. It is about no task.
         *     `usage_review`: a usage review has its report. It is about no task.
         *     `rental`: a rented server ended or cannot end, see `rental`. It is about no task.
         * @enum {string}
         */
        NotificationReason: "human_step" | "needs_attention" | "done" | "runner_not_ready" | "secret_caught" | "proposal" | "grouped" | "default_branch_red" | "orchestrator_not_reacting" | "usage_review" | "runner_disconnected" | "rental";
        /**
         * @description What happened to a rental. `unsaved_work`: work on the server is not
         *     pushed, so the server stays. `unreachable`: the server does not answer,
         *     so nobody can tell whether its work is saved. `cleanup_failed`: the
         *     runner or a cloud resource could not be removed. `ended`: everything is
         *     deleted.
         * @enum {string}
         */
        RentalNotice: "unsaved_work" | "unreachable" | "cleanup_failed" | "ended";
        /**
         * @description `github_login`: the login of `gh` on the runner. `runner_token`: the token of the runner. `variable`: a variable of the runner. `pattern`: something that looks like a token, from a login Windkraft does not know.
         * @enum {string}
         */
        SecretSource: "github_login" | "runner_token" | "variable" | "pattern";
        /** @description The secret a runner caught. It names the login to replace and never holds the value. */
        NotificationSecret: {
            source: components["schemas"]["SecretSource"];
            /**
             * @description The name of the variable, or the kind of token of a `pattern`. Empty for the other sources.
             * @example DB_PASSWORD
             */
            name: string;
            /**
             * @description The name of the runner.
             * @example build-01
             */
            runner: string;
        };
        /** @description The orchestrator that does not react. */
        NotificationOrchestrator: {
            cause: components["schemas"]["OrchestratorNotReactingCause"];
            /** Format: date-time */
            since: string;
            /** @description How many waiting items went to a person. */
            moved: number;
            /** @description How many held items stay with the orchestrator. */
            held_total: number;
            held: {
                number: number;
                /** @description Empty in a push, which has room for the numbers only. */
                title: string;
            }[];
        };
        /** @description A caught secret nobody has closed. It names the login to replace and never holds the value. */
        CaughtSecret: {
            source: components["schemas"]["SecretSource"];
            /**
             * @description The name of the variable, or the kind of token of a `pattern`. Empty for the other sources.
             * @example DB_PASSWORD
             */
            name: string;
            /**
             * @description The name of the runner.
             * @example build-01
             */
            runner: string;
            /** Format: date-time */
            caught_at: string;
        };
        /**
         * @description `replaced`: the login was replaced. `not_a_login`: what a `pattern`
         *     matched is not a real login.
         * @enum {string}
         */
        CaughtSecretResolution: "replaced" | "not_a_login";
        CaughtSecretClose: {
            resolution: components["schemas"]["CaughtSecretResolution"];
        };
        InboxItem: {
            /**
             * Format: uuid
             * @description The ID of the task, of the entry of a proposal, or of the caught secret.
             */
            id: string;
            /** @enum {string} */
            kind: "task" | "proposal" | "secret";
            audience: components["schemas"]["AttentionAudience"];
            level: components["schemas"]["NotificationLevel"];
            /** @description Null for a proposal without a task and for a secret that a run without a task printed. */
            task: components["schemas"]["TaskSummary"] | null;
            /** @description The project of the task. `null` without a task. */
            project_name: string | null;
            /** @description Set for `kind` `secret`, `null` otherwise. */
            secret: components["schemas"]["CaughtSecret"] | null;
            /** @description Set for the kind `proposal`. */
            proposal: components["schemas"]["OrchestratorLogEntry"] | null;
            /** @description How many open proposals this item stands for. */
            open_proposals: number;
            reason: components["schemas"]["InboxReason"];
            human_kind?: (string & components["schemas"]["HumanKind"]) | null;
            /** Format: date-time */
            waiting_since: string;
        };
        InboxList: {
            items: components["schemas"]["InboxItem"][];
            next_cursor: string | null;
            /** @example 4 */
            total: number;
        };
        InboxDoneItem: {
            task: components["schemas"]["TaskSummary"];
            project_name: string;
            /** Format: date-time */
            done_at: string;
        };
        InboxDoneList: {
            items: components["schemas"]["InboxDoneItem"][];
            next_cursor: string | null;
            /** @example 3 */
            total: number;
        };
        /**
         * @description `lost`: the runner stayed away and did not report the run again.
         * @example running
         * @enum {string}
         */
        RunState: "starting" | "running" | "succeeded" | "failed" | "stopped" | "lost";
        /**
         * @description Why a run failed. `usage_limit` does not count towards the one repeat.
         * @enum {string}
         */
        RunFailure: "exit_code" | "no_result" | "invalid_result" | "timeout" | "usage_limit" | "runner_error";
        Run: {
            /** Format: int64 */
            warning_tokens_used?: number | null;
            stopped_by_token_limit?: boolean;
            /** Format: int64 */
            weighted_tokens?: number | null;
            warning_reached?: boolean;
            stop_reached?: boolean;
            /** @enum {string} */
            token_check?: "live" | "completion" | "unavailable";
            /** @description Zero or 4000 through 128000 characters. */
            command_output_chars?: number | null;
            /** Format: int64 */
            run_warning_tokens?: number | null;
            /** Format: int64 */
            run_stop_tokens?: number | null;
            /** Format: int64 */
            task_limit_tokens?: number | null;
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            session_id: string;
            /** @example 1 */
            attempt: number;
            /**
             * Format: uuid
             * @description The workflow of the run. `null` for a turn of the orchestrator, an old turn of a chat, an old sorting and older runs.
             */
            workflow_id?: string | null;
            /**
             * @description The revision of the workflow the run took its text from. `null` like `workflow_id`, and for runs older than revisions.
             * @example 3
             */
            workflow_revision?: number | null;
            /**
             * @description The version of the server that wrote the brief. `null` for older runs.
             * @example 0.9.0
             */
            release?: string | null;
            /** @description The SHA-256 of the rules and the instruction in the brief, 64 hexadecimal characters. `null` for older runs. */
            rules_hash?: string | null;
            /** @description The skills repository an older run took its rules from, from a release up to 0.8. `null` for every run of a release after 0.8. */
            skills_repository_url?: string | null;
            /**
             * @description The commit of the skills repository an older run used, 40 hexadecimal characters. `null` for every run of a release after 0.8.
             * @example 3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b
             */
            skills_commit?: string | null;
            /**
             * Format: int64
             * @description The size of the brief file as the agent got it, in bytes. It does not hold what the agent program loads itself. `null` when the run ended before the brief was complete, for a run of an older runner and for older runs.
             * @example 49152
             */
            brief_bytes: number | null;
            /** @description The plugins the session loaded, without built-in ones, also those the repository does not enable. An empty list is none. `null` is unknown: the program has no plugin inventory, the plugins could not be listed, or the runner or the run is older. */
            plugins: components["schemas"]["RunPlugin"][] | null;
            /**
             * @description The names of the skills the run used, each once, sorted. An empty list is none. `null` is unknown: the agent program is not Claude Code, the runner collects no usage, the run reported no request, or the runner or the run is older.
             * @example [
             *       "skills:go",
             *       "commit"
             *     ]
             */
            skills: string[] | null;
            state: components["schemas"]["RunState"];
            /** @description The outcome key the agent returned. */
            outcome?: string | null;
            failure?: (string & components["schemas"]["RunFailure"]) | null;
            failure_detail?: string | null;
            exit_code?: number | null;
            /** @example 200 */
            cols: number;
            /** @example 50 */
            rows: number;
            /**
             * Format: int64
             * @description The number of bytes of terminal output the server holds, at most 50 MiB. Later output is not kept.
             * @example 48213
             */
            recording_size: number;
            /** Format: date-time */
            started_at?: string | null;
            /** Format: date-time */
            ended_at?: string | null;
            /** Format: date-time */
            created_at: string;
            /** @description What the agent used in this run. `null` when the runner reported nothing, for example an agent type that exports no usage or a runner that does not collect it. */
            usage?: components["schemas"]["RunUsage"] | null;
        };
        /** @description One plugin a session loads. Built-in plugins are left out. */
        RunPlugin: {
            /**
             * @description `name@marketplace`, or the name alone for Antigravity.
             * @example skills@example-market
             */
            id: string;
            /**
             * @description The version, or empty when the plugin has none.
             * @example 1.4.0
             */
            version: string;
        };
        /** @description What a run started with and what of it the agent used. `null` is unknown, an empty list is none. */
        RunContext: {
            /**
             * Format: int64
             * @description The size of the brief file as the agent gets it.
             * @example 49152
             */
            brief_bytes: number | null;
            /** @description The plugins the session loads. */
            plugins: components["schemas"]["RunPlugin"][] | null;
            /** @description The names of the used skills, each once, sorted. */
            skills: string[] | null;
        };
        /**
         * @description The tokens and the estimated cost of the requests the agent made in one run. The numbers are
         *     collected on the host of the runner, from the telemetry or the output of the agent, and cover a
         *     failed, stopped or timed out run as well. Claude Code reports a cost. For a request without one,
         *     Windkraft estimates it from the list price of the model.
         */
        RunUsage: {
            /**
             * Format: int64
             * @description The number of requests to the model API that the runner counted.
             * @example 12
             */
            requests: number;
            /**
             * Format: int64
             * @description The number of those requests that carry a cost. The cost is incomplete when this is less than `requests`.
             * @example 12
             */
            costed_requests: number;
            /**
             * Format: int64
             * @description The costed requests whose cost Windkraft estimated from list prices, because the agent reported none. It is part of `costed_requests`.
             * @example 0
             */
            estimated_requests: number;
            /**
             * Format: int64
             * @description The input tokens, without the tokens read from and written to the cache.
             * @example 12345
             */
            input_tokens: number;
            /**
             * Format: int64
             * @example 3210
             */
            output_tokens: number;
            /**
             * Format: int64
             * @example 98765
             */
            cache_read_tokens: number;
            /**
             * Format: int64
             * @example 4321
             */
            cache_creation_tokens: number;
            /**
             * Format: double
             * @description The share of the input that came from the cache, 0 to 1: cache read / (input + cache read +
             *     cache write). Output is not in it. `null` without such tokens.
             * @example 0.89
             */
            cache_share: number | null;
            /**
             * Format: double
             * @description The estimated cost in US dollars: the sum of the costs of the requests that have one.
             * @example 0.42
             */
            cost_usd: number;
            /**
             * @description The names of the models that answered, sorted. A request whose program named no model counts
             *     in the sums and adds no name, so the list can be empty.
             * @example [
             *       "claude-sonnet-5-5"
             *     ]
             */
            models: string[];
            /**
             * @description Always `true`. The cost is an estimate at list price, by the agent or by Windkraft, not an invoice. An account
             *     with a subscription pays no such amount. An agent that was ended may not have reported its last
             *     requests.
             */
            approximate: boolean;
        };
        /**
         * @description One agent session per task and step. Sessions end when the task is done, canceled or rebound.
         *     A session of a message is the sorting of that message: it has no task. A session of a turn of a chat, from
         *     before the chats became concept tasks, names the concept task of its chat. A chat without a project became
         *     no task, and its sessions name none.
         *     A session of an opinion round is one run of the round. It names the task of the round, and the run is no step of that task.
         *     A session of a usage review has no task.
         */
        Session: {
            /** Format: uuid */
            id: string;
            /**
             * Format: uuid
             * @description The task of the session, also of a run of an opinion round. `null` for a turn of the orchestrator, for the sorting of a message and for a turn of an old chat without a project.
             */
            task_id: string | null;
            task_number: number | null;
            task_title: string | null;
            /**
             * Format: uuid
             * @description The turn of the orchestrator. Its owner is shown as "Orchestrator".
             */
            orchestrator_turn_id: string | null;
            /**
             * Format: uuid
             * @description The message of a sorting. `null` for every other session.
             */
            message_id: string | null;
            /**
             * Format: uuid
             * @description The opinion round of the run. `null` for every other session.
             */
            opinion_round_id: string | null;
            /**
             * Format: uuid
             * @description The usage review of the run. `null` for every other session.
             */
            usage_review_id: string | null;
            /**
             * @description The projects the session belongs to, sorted by name. Empty when there is none.
             *     A session of a task has the project of the task, also a turn of an old chat that became a concept task.
             *     The sorting of a message has the project of the task it created or of the concept task of the chat it opened or continued, and none while it sorts or when it failed.
             */
            projects: components["schemas"]["SessionProject"][];
            step_key: components["schemas"]["StepKey"];
            step_name: string;
            /** Format: uuid */
            runner_id: string;
            /** @description The name of the runner, also when it is deleted. */
            runner_name: string;
            /**
             * @description The provider account the session runs on. Empty for a session from before accounts.
             * @example claude-a
             */
            account: string;
            agent_type: components["schemas"]["AgentType"];
            /** @description The model the session started with. Empty for the default of the program. */
            model: string;
            /**
             * @description The thinking level the session started with. Empty for the default of the program.
             * @example high
             */
            thinking: string;
            runs: components["schemas"]["Run"][];
            ended: boolean;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        SessionProject: {
            /** Format: uuid */
            id: string;
            /** @example shop */
            name: string;
        };
        SessionList: {
            items: components["schemas"]["Session"][];
            next_cursor: string | null;
        };
        AgentTypeState: {
            agent_type: components["schemas"]["AgentType"];
            /** @description Sum over the connected runners that take work. */
            slots: number;
            running: number;
        };
        /** @description Runs of this agent type on this account pause until `paused_until` unless a fresh reading shows quota left in the affected window sooner. */
        LimitPause: {
            /** @example personal */
            account: string;
            agent_type: components["schemas"]["AgentType"];
            /** Format: date-time */
            paused_until: string;
        };
        /** @description The budgets of one account. At least one of the two values must be set. */
        BudgetUpdate: {
            /** @example team-api */
            account: string;
            /**
             * Format: double
             * @example 200
             */
            monthly_usd?: number | null;
            /**
             * Format: double
             * @example 20
             */
            daily_usd?: number | null;
        };
        /** @description The budgets of an account in estimated US dollars at list price, and what it spent today and this month. */
        Budget: {
            /** @example team-api */
            account: string;
            /**
             * Format: double
             * @description `null` without a monthly budget.
             * @example 200
             */
            monthly_usd: number | null;
            /**
             * Format: double
             * @description `null` without a daily budget.
             * @example 20
             */
            daily_usd: number | null;
            /**
             * Format: double
             * @description The estimated cost of the runs that ended in the current UTC month.
             * @example 42.5
             */
            spent_usd: number;
            /**
             * Format: double
             * @description The estimated cost of the runs that ended in the current UTC day.
             * @example 3.2
             */
            spent_today_usd: number;
            /**
             * Format: date-time
             * @description The start of the current UTC month.
             */
            period_start: string;
            /**
             * Format: date-time
             * @description The start of the current UTC day.
             */
            day_start: string;
            /** @description The account spent its daily or its monthly budget, so no new run starts on its runners until the day or the month ends. */
            exceeded: boolean;
        };
        /**
         * @description The model family of an account. The family rule keeps a review away from the family that wrote the change.
         * @enum {string}
         */
        ProviderFamily: "anthropic" | "openai" | "google" | "other";
        /**
         * @description `subscription`: a flat plan with a quota. `api`: paid per use, so it needs a budget. `unknown`: the scheduler
         *     parks every run of the account until an admin sets it.
         * @enum {string}
         */
        ProviderBilling: "subscription" | "api" | "unknown";
        ProviderAccountWrite: {
            /** @example claude-a */
            name: string;
            family: components["schemas"]["ProviderFamily"];
            billing: components["schemas"]["ProviderBilling"];
            /**
             * @description The share of the limit that stays unused.
             * @example 20
             */
            reserve_percent: number;
            /** @description Whether the account may serve a public project. */
            public_projects: boolean;
        };
        /** @description The fields to change. A field that is absent stays. */
        ProviderAccountPatch: {
            /**
             * @description A new name of the account.
             * @example claude-b
             */
            name?: string;
            family?: components["schemas"]["ProviderFamily"];
            billing?: components["schemas"]["ProviderBilling"];
            reserve_percent?: number;
            public_projects?: boolean;
        };
        /**
         * @description Why a limit has no value. `not_reported`: no run has reported it yet. `program_has_no_reading`: the program
         *     has no way to show it. `api_key`: the host signs in with an API key, which has no plan limit. `read_failed`:
         *     the program did not answer.
         * @enum {string}
         */
        ProviderLimitUnavailable: "not_reported" | "program_has_no_reading" | "api_key" | "read_failed";
        /** @description One limit of an account as its program reported it. Nothing is guessed. */
        ProviderLimit: {
            /**
             * @description `five_hour`, `week` or `model:<name>` for the limit of one model.
             * @example five_hour
             */
            window: string;
            /** @description The share that is left. `null` when `unavailable` is set. */
            left_percent: number | null;
            /** Format: date-time */
            resets_at: string | null;
            /**
             * Format: date-time
             * @description When a runner read it.
             */
            observed_at: string;
            unavailable: components["schemas"]["ProviderLimitUnavailable"] | null;
        };
        /** @description The tokens the runs of the account used, of all four kinds, input, output, cache read and cache write. */
        ProviderAccountUsage: {
            /**
             * Format: int64
             * @description Since the start of the UTC day.
             */
            today_tokens: number;
            /**
             * Format: int64
             * @description Since the start of the UTC week, which starts on Monday.
             */
            week_tokens: number;
        };
        /** @description One runner an account is on, with the sign-in state of the host. No credential is part of it. */
        ProviderAccountRunner: {
            /** Format: uuid */
            runner_id: string;
            runner_name: string;
            agent_type: components["schemas"]["AgentType"];
            slots: number;
            sign_in: components["schemas"]["RunnerSignIn"];
            /**
             * @description The command to run on the host to sign in. `null` for a program that has none.
             * @example claude auth login
             */
            sign_in_command: string | null;
        };
        ProviderAccountList: {
            items: components["schemas"]["ProviderAccount"][];
            /**
             * @description The thinking levels each agent program takes, keyed by agent type. A program without levels has an
             *     empty list. A model of Antigravity whose name ends in a level takes none, because the name is the
             *     switch there: the server answers `invalid_thinking` for it.
             * @example {
             *       "claude": [
             *         "low",
             *         "medium",
             *         "high"
             *       ],
             *       "opencode": []
             *     }
             */
            thinking_levels: {
                [key: string]: components["schemas"]["ThinkingLevel"][];
            };
            /**
             * @description The model names each agent program offers, for a choice in the app, keyed by agent type. A step
             *     accepts any other name that fits the pattern of `RunChoice`.
             * @example {
             *       "claude": [
             *         "opus",
             *         "sonnet",
             *         "haiku"
             *       ]
             *     }
             */
            known_models: {
                [key: string]: string[];
            };
        };
        ProviderAccount: {
            /** @example claude-a */
            name: string;
            family: components["schemas"]["ProviderFamily"];
            /** @description The agent program the account signs in with. It follows from the family. Read only. */
            provider: components["schemas"]["AgentType"];
            billing: components["schemas"]["ProviderBilling"];
            /** @example 20 */
            reserve_percent: number;
            public_projects: boolean;
            /** @description The limits the programs of the account reported, tightest first. Read only. */
            limits: components["schemas"]["ProviderLimit"][];
            usage: components["schemas"]["ProviderAccountUsage"];
            runners: components["schemas"]["ProviderAccountRunner"][];
            /**
             * Format: date-time
             * @description Expiry of the current usage limit pause. A fresh reading with quota left in the affected window can end it sooner. Read only.
             */
            paused_until?: string | null;
            /**
             * @description The first reason that stops the account from taking a run now, null when none. Read only.
             * @enum {string|null}
             */
            blocked_by: "billing_unknown" | "api_without_budget" | "limit_pause" | "budget_spent" | "below_reserve" | null;
        };
        /** @description No run starts on a runner with this account before `until`. It spent its daily or its monthly budget. */
        BudgetStop: {
            /** @example team-api */
            account: string;
            /**
             * @description Which budget the account spent. If both are spent, the one that ends later.
             * @enum {string}
             */
            period: "day" | "month";
            /**
             * Format: double
             * @description What the account spent in the period.
             */
            spent_usd: number;
            /**
             * Format: double
             * @description The budget of the period.
             */
            budget_usd: number;
            /**
             * Format: date-time
             * @description The start of the next UTC day or month.
             */
            until: string;
        };
        /**
         * @default all
         * @enum {string}
         */
        UsageSessions: "all" | "runs" | "external";
        /** @description A computer that reports the usage of sessions outside Windkraft, without its token. */
        UsageReporter: {
            /** Format: uuid */
            id: string;
            /** @example laptop */
            name: string;
            /** @example claude-a */
            account: string;
            agent_type: components["schemas"]["AgentType"];
            /**
             * Format: date-time
             * @description `null` while it never reported.
             */
            last_report_at: string | null;
            /** Format: date-time */
            created_at: string;
        };
        UsageReporterCreate: {
            /** @example laptop */
            name: string;
            /** @example claude-a */
            account: string;
        };
        UsageReporterCreated: {
            reporter: components["schemas"]["UsageReporter"];
            /**
             * @description Shown once.
             * @example wku_example_token
             */
            token: string;
        };
        UsageReporterList: {
            items: components["schemas"]["UsageReporter"][];
        };
        ExternalUsageSubmission: {
            requests: components["schemas"]["ExternalUsageRequest"][];
        };
        /** @description One request to a model. It holds numbers, the model and two hashes, nothing of the content. */
        ExternalUsageRequest: {
            /** @description The SHA-256 of the request ID in hex. */
            request_hash: string;
            /** @description The SHA-256 of the session ID in hex. */
            session_hash: string;
            /** @example claude-sonnet-5-6 */
            model: string;
            /** Format: date-time */
            occurred_at: string;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /**
             * Format: int64
             * @description The tokens written to the cache for 5 minutes.
             */
            cache_write_short_tokens: number;
            /**
             * Format: int64
             * @description The tokens written to the cache for 1 hour.
             */
            cache_write_long_tokens: number;
        };
        ExternalUsageReceipt: {
            /** @description The name of the computer. */
            name: string;
            account: string;
            /**
             * Format: int64
             * @description The requests that were new.
             */
            added: number;
            /**
             * Format: int64
             * @description The requests that were stored before, by a computer or by a run.
             */
            known: number;
            /**
             * Format: int64
             * @description The requests outside the limits. They are not stored.
             */
            refused: number;
        };
        /** @description The sums of external sessions. `runs` and `run_seconds` are 0. */
        ExternalUsageTotals: components["schemas"]["UsageSums"] & {
            /**
             * Format: int64
             * @description The sessions, each once.
             */
            sessions: number;
        };
        ExternalUsageRow: components["schemas"]["UsageSums"] & {
            /** @description The name of the computer. */
            name: string;
            account: string;
            model: string;
            /** Format: int64 */
            sessions: number;
            /** Format: date-time */
            last_request_at: string;
        };
        ExternalUsageReport: {
            /** Format: date */
            from: string;
            /**
             * Format: date
             * @description The last day, inclusive.
             */
            to: string;
            /** @description The cost is an estimate at list price. Always true. */
            approximate: boolean;
            rows: components["schemas"]["ExternalUsageRow"][];
            totals: components["schemas"]["ExternalUsageTotals"];
        };
        /**
         * @description The dimension a report splits by. `provider` is the account of the run and its agent type, such as
         *     `personal/claude`, and `""` for a run without an account. `agent_type` is the agent program of the session: `claude`, `codex`,
         *     `antigravity` or `opencode`.
         * @enum {string}
         */
        UsageGroupBy: "project" | "account" | "model" | "task" | "step" | "provider" | "agent_type";
        UsageSums: {
            /**
             * Format: int64
             * @description The runs that ended, with or without a usage report.
             */
            runs: number;
            /** Format: int64 */
            requests: number;
            /**
             * Format: int64
             * @description The requests that carry a cost. The cost is incomplete when this is less than `requests`.
             */
            costed_requests: number;
            /**
             * Format: int64
             * @description The costed requests whose cost Windkraft estimated from list prices, because the agent reported none. It is part of `costed_requests`.
             */
            estimated_requests: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_creation_tokens: number;
            /**
             * Format: double
             * @description The estimated cost in US dollars at list price.
             */
            cost_usd: number;
            /**
             * Format: double
             * @description The time between start and end of the runs that started.
             */
            run_seconds: number;
            /**
             * Format: double
             * @description The share of the input that came from the cache, 0 to 1: cache read / (input + cache read +
             *     cache write). Output is not in it. `null` without such tokens.
             */
            cache_share: number | null;
            /**
             * Format: int64
             * @description The requests whose cost is split by kind of token. A request is left out when its model has no list
             *     price, when it has no cost, or when it was deleted before the server could split it.
             */
            split_requests: number;
            /** @description The estimated cost by kind of token. `null` when `split_requests` is 0. */
            cost_by_kind: components["schemas"]["UsageCostByKind"] | null;
            /**
             * Format: double
             * @description What the cache saved: what the same requests would have cost with all input at the input price,
             *     less their cost. The higher price of cache writes counts against it, so it can be negative. An
             *     estimate. Only the split requests count. `null` when `split_requests` is 0.
             */
            cache_saved_usd: number | null;
        };
        /**
         * @description The estimated cost split into the kinds of tokens. The five parts add up to the cost. What cannot be
         *     split is `not_split`.
         */
        UsageCostByKind: {
            input: components["schemas"]["UsageCostPart"];
            output: components["schemas"]["UsageCostPart"];
            cache_read: components["schemas"]["UsageCostPart"];
            cache_write: components["schemas"]["UsageCostPart"];
            not_split: components["schemas"]["UsageCostPart"];
        };
        UsageCostPart: {
            /**
             * Format: double
             * @description The estimated cost in US dollars at list price.
             */
            cost_usd: number;
            /**
             * Format: double
             * @description The part of the whole cost, 0 to 1. `null` when the cost is 0.
             */
            share: number | null;
        };
        /** @description The sums of one key over the whole range. */
        UsageGroup: components["schemas"]["UsageSums"] & {
            /** @description As in a row. */
            key: string;
            /** @description The newest label of the key in the range. */
            label: string;
            /** @description As in a row. */
            family: components["schemas"]["ProviderFamily"] | null;
            /**
             * Format: int64
             * @description The merged pull requests of the rows of the key, added up. Set for group `project`, `null` for the other groups.
             */
            merged_pull_requests: number | null;
            /** @description The changes of the rows of the key, added up. Set and `null` as `merged_pull_requests`. */
            merged_changes: components["schemas"]["UsageMergedChanges"] | null;
        };
        /** @description The days of the same length directly before the range, with the same filters. */
        UsagePreviousDays: {
            /** Format: date */
            from: string;
            /**
             * Format: date
             * @description The last day, inclusive.
             */
            to: string;
            totals: components["schemas"]["UsageSums"];
        };
        /** @description The range of the same length directly before the range, with the same filters. */
        UsagePreviousRange: {
            /** Format: date-time */
            from: string;
            /**
             * Format: date-time
             * @description Exclusive.
             */
            to: string;
            totals: components["schemas"]["UsageSums"];
        };
        /**
         * @description Per run: the tokens and the cost of the runs in the range / the runs that ended in the range, also those
         *     that reported no usage. Per merged pull request: the tokens and the cost of the runs in the range / the
         *     pull requests merged in the range. External sessions count in neither. `null` when there is nothing to
         *     divide by. Tokens are those of every kind.
         */
        UsageAverages: {
            /** Format: double */
            tokens_per_run: number | null;
            /** Format: double */
            cost_usd_per_run: number | null;
            /**
             * Format: double
             * @description Period tokens divided by the period merge count.
             */
            tokens_per_merged_pull_request: number | null;
            /** Format: double */
            cost_usd_per_merged_pull_request: number | null;
        };
        /**
         * @description The runs that did not succeed, or that are a later run of the same step of a task, with their cost.
         *     Each run counts once, by the rule of the activity statistics. A run without a task can only count as
         *     failed.
         */
        UsageFailedRuns: {
            /** Format: int64 */
            runs: number;
            /** Format: double */
            cost_usd: number;
            /**
             * Format: double
             * @description The part of the cost of the runs, 0 to 1, without external sessions. `null` when that cost is 0.
             */
            cost_share: number | null;
        };
        UsageReportRow: components["schemas"]["UsageSums"] & {
            /**
             * Format: date
             * @description The UTC day the runs ended.
             */
            day: string;
            /** @description The project id, the account, the model, the task id, the step key or the provider. `null` without a group, `""` for a run without a project, task or account. */
            key: string | null;
            /** @description The name of the project, `#number title` of a task, the name of a step, otherwise the same as `key`. */
            label: string | null;
            /**
             * @description The model family. Group `model`: the family from the model catalog of the server, `null` for a model
             *     that is not in it and for an empty model. Groups `account` and `provider`: the family of the provider
             *     account. Group `agent_type`: the family of the agent program, `null` for `opencode`, which takes any
             *     provider. `null` for every other group and without a group.
             */
            family: components["schemas"]["ProviderFamily"] | null;
            /**
             * Format: int64
             * @description The tasks whose pull request was merged in the row, see `UsageReport`. Set without a group and for group
             *     `project`, `null` for the other groups, because a merged pull request has no single account, model or
             *     step.
             */
            merged_pull_requests: number | null;
            /**
             * @description The changes of the merged tasks of the row, see `UsageMergedChanges`. A task is in the row of its
             *     last merge with line counts. Set and `null` as `merged_pull_requests`.
             */
            merged_changes: components["schemas"]["UsageMergedChanges"] | null;
        };
        /**
         * @description The changed lines of merged pull requests and the tokens they took, after the filters. Tokens per changed
         *     line is `tokens` divided by the sum of the two line counts. It has no value with 0 tasks or 0 lines.
         *
         *     A task counts when it has, in the range, a finished check with outcome `ok`, action `merge_pull_request`
         *     or `wait_for_merge` and stored line counts, and its ended runs reported tokens. Its lines are the sum over
         *     its different pull requests merged in the range, each once. Its tokens are those of all four kinds over
         *     all its ended runs, with the runs of its opinion rounds, whenever they ended. The whole task counts at its
         *     last merge with line counts in the range, so the rows add up to the total. The project and the account
         *     choose the tasks. The account does not narrow their tokens. Merges without line counts and work without a
         *     merge are not in it. Generated files count.
         */
        UsageMergedChanges: {
            /**
             * Format: int64
             * @description The merged tasks with line counts.
             */
            tasks: number;
            /**
             * Format: int64
             * @description Added lines, as GitHub counts them.
             */
            lines_added: number;
            /**
             * Format: int64
             * @description Removed lines, as GitHub counts them.
             */
            lines_removed: number;
            /**
             * Format: int64
             * @description The tokens of all ended runs of those tasks.
             */
            tokens: number;
        };
        UsageReport: {
            /** Format: date */
            from: string;
            /**
             * Format: date
             * @description The last day, inclusive.
             */
            to: string;
            group_by?: components["schemas"]["UsageGroupBy"] | null;
            /** @description The cost is an estimate at list price. Always true. */
            approximate: boolean;
            rows: components["schemas"]["UsageReportRow"][];
            totals: components["schemas"]["UsageSums"];
            /** @description The sums of each key over the whole range, most tokens first, then by key. Empty without `group_by`. */
            groups: components["schemas"]["UsageGroup"][];
            /** @description The period before. `null` with `group_by`. The change of the cache share is the share of the range less the share of this period, in percentage points. */
            previous: components["schemas"]["UsagePreviousDays"] | null;
            /** @description `null` with `group_by`. */
            averages: components["schemas"]["UsageAverages"] | null;
            /** @description `null` with `group_by`. */
            failed_or_repeated: components["schemas"]["UsageFailedRuns"] | null;
            /**
             * Format: int64
             * @description The tasks whose pull request was merged in the range, after the filters. A merge is a finished check
             *     with outcome `ok` and action `merge_pull_request` or `wait_for_merge`, counted at its `finished_at`,
             *     once per task and day or bucket. With `account` set, a merge counts only when the task had an ended run
             *     on that account.
             */
            merged_pull_requests: number;
            merged_changes: components["schemas"]["UsageMergedChanges"];
        };
        /**
         * @description The one kind of an open task at a moment. `runner` waits for a slot or a runner, `limit` for quota or
         *     budget, `dependency` for another task, `person` and `orchestrator` for who acts next. `other` is everything
         *     else; `reason` names it.
         * @enum {string}
         */
        TaskActivityKind: "running" | "checking" | "runner" | "limit" | "dependency" | "person" | "orchestrator" | "other";
        ActivityWaitingCounts: {
            /** Format: int64 */
            total: number;
            /** Format: int64 */
            runner: number;
            /** Format: int64 */
            limit: number;
            /** Format: int64 */
            dependency: number;
            /** Format: int64 */
            person: number;
            /** Format: int64 */
            orchestrator: number;
            /** Format: int64 */
            other: number;
        };
        ActivityClosedCounts: {
            /** Format: int64 */
            done: number;
            /** Format: int64 */
            canceled: number;
        };
        ActivityToday: {
            /**
             * Format: date
             * @description Today in the time zone.
             */
            date: string;
            time_zone: string;
            /** Format: int64 */
            open: number;
            /** Format: int64 */
            backlog: number;
            /** Format: int64 */
            running: number;
            waiting: components["schemas"]["ActivityWaitingCounts"];
            closed: components["schemas"]["ActivityClosedCounts"];
        };
        TaskActivityPoint: {
            /**
             * Format: date-time
             * @description The start of the bucket.
             */
            start: string;
            kind: components["schemas"]["TaskActivityKind"];
            /**
             * @description Why the task is in the kind: the recorded waiting reason such as `no_slot`, `new`, `no_audience`
             *     when the person was not recorded, or empty when no reason was recorded.
             */
            reason: string;
            /**
             * Format: double
             * @description The number of tasks on average over the recorded part of the bucket.
             */
            average: number;
        };
        ActivityWaits: {
            /**
             * Format: int64
             * @description Waits that ended in the range.
             */
            count: number;
            /** Format: double */
            median_seconds?: number | null;
            /**
             * Format: double
             * @description The 90th percentile.
             */
            slowest_tenth_seconds?: number | null;
            /**
             * Format: int64
             * @description Waits that are still open now.
             */
            open: number;
            /** Format: double */
            oldest_open_seconds?: number | null;
        };
        ActivityDurations: {
            /** Format: int64 */
            count: number;
            /** Format: double */
            median_seconds?: number | null;
            /** Format: double */
            slowest_tenth_seconds?: number | null;
        };
        ActivityDay: {
            /** Format: date */
            date: string;
            /** Format: int64 */
            opened: number;
            /** Format: int64 */
            done: number;
            /** Format: int64 */
            canceled: number;
        };
        TaskActivity: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @enum {string} */
            bucket: "5m" | "15m" | "1h" | "6h" | "1d";
            time_zone: string;
            /**
             * Format: date-time
             * @description The start of the history. Null while nothing is recorded.
             */
            recorded_from: string | null;
            points: components["schemas"]["TaskActivityPoint"][];
            waits: {
                runner: components["schemas"]["ActivityWaits"];
                person: components["schemas"]["ActivityWaits"];
                orchestrator: components["schemas"]["ActivityWaits"];
            };
            start_to_done: components["schemas"]["ActivityDurations"];
            /** @description Every day of the range in the time zone, also the first and last one as a whole. */
            days: components["schemas"]["ActivityDay"][];
        };
        RunnerLoadPoint: {
            /** Format: date-time */
            start: string;
            /** Format: double */
            cpu_percent?: number | null;
            /** Format: double */
            memory_percent?: number | null;
            /** @description Slots at the end of the bucket, 0 while paused or outside its hours. */
            slots?: number | null;
        };
        RunnerLoad: {
            /** Format: uuid */
            runner_id: string;
            name: string;
            points: components["schemas"]["RunnerLoadPoint"][];
        };
        AccountQuotaPoint: {
            /** Format: date-time */
            start: string;
            left_percent: number;
            /** @description The limit with the least left. */
            window: string;
        };
        AccountQuota: {
            account: string;
            points: components["schemas"]["AccountQuotaPoint"][];
        };
        ResourceActivity: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @enum {string} */
            bucket: "5m" | "15m" | "1h" | "6h" | "1d";
            /**
             * Format: date-time
             * @description The start of the recorded slots and quota.
             */
            recorded_from: string | null;
            runners: components["schemas"]["RunnerLoad"][];
            accounts: components["schemas"]["AccountQuota"][];
        };
        /** @description A stretch in which a limit had one value. */
        LimitSpan: {
            /** Format: date-time */
            from: string;
            /**
             * Format: date-time
             * @description The end of the stretch, exclusive.
             */
            to: string;
            left_percent: number;
            /**
             * Format: date-time
             * @description When the limit of this stretch starts again.
             */
            resets_at: string | null;
        };
        LimitWindow: {
            /**
             * @description `five_hour`, `week` or `model:<name>`.
             * @example week
             */
            window: string;
            spans: components["schemas"]["LimitSpan"][];
        };
        AccountLimits: {
            account: string;
            windows: components["schemas"]["LimitWindow"][];
        };
        LimitActivity: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            accounts: components["schemas"]["AccountLimits"][];
        };
        /** @enum {string} */
        ActivityFindingKey: "too_little_history" | "more_slots" | "slots_full_host_busy" | "slots_full_host_unknown" | "runner_missing" | "limit" | "person" | "orchestrator" | "dependency" | "paused" | "little_work" | "not_recorded" | "nothing_stands_out";
        /** @description A key and the numbers it says. Which numbers are set depends on the key. */
        ActivityFinding: {
            key: components["schemas"]["ActivityFindingKey"];
            /** Format: double */
            recorded_seconds?: number;
            /**
             * Format: double
             * @description Share of the recorded time, 0 to 1.
             */
            full_share?: number;
            /**
             * Format: double
             * @description Average use of the slots, 0 to 1.
             */
            use_share?: number;
            /**
             * Format: double
             * @description Task time this finding is about.
             */
            held_seconds?: number;
            /**
             * Format: double
             * @description Share of the held time, 0 to 1.
             */
            share?: number;
            /** Format: int64 */
            waits?: number;
            /** Format: double */
            median_seconds?: number;
            /** Format: double */
            slowest_tenth_seconds?: number;
            /** @description The largest runner reason. */
            reason?: string;
            /** Format: uuid */
            runner_id?: string;
            runner_name?: string;
            /** Format: double */
            cpu_percent?: number;
            /** Format: double */
            memory_percent?: number;
            account?: string;
            window?: string;
            left_percent?: number;
        };
        OrchestratorActivity: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @description Always three items, `built_in`/`sort`, `built_in`/`decide` and `external`/`decide`. */
            turns: components["schemas"]["OrchestratorActivityTurns"][];
            /**
             * @description One item for every row of the authority, in its order. All five numbers go by the time the entry of
             *     the log was created, so a later take back changes the number of the range in which the action
             *     happened. Refused and failed entries and open proposals are in none of them.
             */
            decisions: components["schemas"]["OrchestratorActivityDecisions"][];
            answers: components["schemas"]["OrchestratorActivityAnswers"];
        };
        OrchestratorActivityTurns: {
            source: components["schemas"]["OrchestratorTurnSource"];
            stage: components["schemas"]["OrchestratorTurnStage"];
            /**
             * Format: int64
             * @description The turns created in the range, in every state. A repeated attempt is not a second turn.
             */
            turns: number;
            /**
             * Format: int64
             * @description The runs of these turns, also those that ended after the range.
             */
            runs: number;
            /**
             * Format: int64
             * @description The runs that reported usage. With 0, the tokens and the cost are null.
             */
            runs_with_usage: number;
            /** Format: int64 */
            input_tokens: number | null;
            /** Format: int64 */
            output_tokens: number | null;
            /** Format: int64 */
            cache_read_tokens: number | null;
            /** Format: int64 */
            cache_creation_tokens: number | null;
            /**
             * Format: double
             * @description At list price, as the agents reported it or Windkraft estimated it. Null when no run has a cost.
             */
            cost_usd: number | null;
        };
        OrchestratorActivityDecisions: {
            key: components["schemas"]["OrchestratorKey"];
            /** @description The mode of the row now. */
            mode: components["schemas"]["OrchestratorAuthorityMode"];
            /**
             * Format: int64
             * @description Done or taken back, and never a proposal. Passing a task on is left out.
             */
            alone: number;
            /**
             * Format: int64
             * @description Proposals a person accepted, done or taken back.
             */
            accepted: number;
            /**
             * Format: int64
             * @description Tasks passed on to a person. Setting the level of a task counts as alone.
             */
            passed_on: number;
            /**
             * Format: int64
             * @description Proposals a person declined.
             */
            declined: number;
            /**
             * Format: int64
             * @description Actions a person took back. Each one is also in alone or accepted.
             */
            taken_back: number;
        };
        /** @description How long a person took to answer, for the answers given in the range. */
        OrchestratorActivityAnswers: {
            /** @description All cases of the three kinds together. */
            total: components["schemas"]["ActivityDurations"];
            /** @description From the proposal to the first decision, accepted or declined. */
            proposals: components["schemas"]["ActivityDurations"];
            /** @description Answered questions and cards of the conversation, from asked to answered. Closed ones do not count. */
            questions: components["schemas"]["ActivityDurations"];
            /**
             * @description Tasks passed on to a person, for as long as they waited for the person. A task that a picked option of a
             *     question answered counts only as that question. They reach back only as far as the usage retention.
             */
            passed_on: components["schemas"]["ActivityDurations"];
        };
        ActivityReading: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** Format: date-time */
            recorded_from: string | null;
            findings: components["schemas"]["ActivityFinding"][];
        };
        /**
         * @description `runner` splits by the runner of the session, `account` by the provider account of the run and `step`
         *     by the kind of work: the key of the workflow step, `@chat` for an old turn of a chat, `@sort` for an old
         *     sorting of a message, `@orchestrator` for a turn of the orchestrator, `@opinion` for a run of an opinion round and `@usage_review` for a run of a usage review.
         * @enum {string}
         */
        RunGroupBy: "runner" | "account" | "step";
        RunLoad: {
            /**
             * Format: date-time
             * @description The start of the bucket.
             */
            start: string;
            /**
             * Format: double
             * @description The time the runs were live in the bucket, added up.
             */
            run_seconds: number;
            /**
             * Format: double
             * @description `run_seconds` divided by the length of the bucket, the number of runs live at the same time on
             *     average. A bucket that is not over divides by the time that has passed.
             */
            average: number;
            /** @description The most runs that were live at the same moment in the bucket. */
            peak: number;
        };
        RunActivityPoint: components["schemas"]["RunLoad"] & {
            /**
             * @description The ID of the runner, the name of the account, the step key, `@chat`, `@sort`, `@orchestrator`, `@opinion` or
             *     `@usage_review`. Empty for a run without an account.
             */
            key: string;
            /** @description The name of the runner, of the account or of the step. Empty for a run without an account. */
            label: string;
        };
        RunActivity: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @enum {string} */
            bucket: "5m" | "15m" | "1h" | "6h" | "1d";
            group_by: components["schemas"]["RunGroupBy"];
            /** @description Each bucket over all groups. The averages of the groups add up to it, the peaks need not. */
            buckets: components["schemas"]["RunLoad"][];
            /** @description Each bucket split by the group. */
            points: components["schemas"]["RunActivityPoint"][];
        };
        RunEndingCounts: {
            /**
             * Format: int64
             * @description Succeeded, and the task or the conversation went on.
             */
            done: number;
            /**
             * Format: int64
             * @description Succeeded with an outcome that leads to an earlier step of the revision of the task. A task without one takes the newest revision of its workflow.
             */
            sent_back: number;
            /**
             * Format: int64
             * @description Failed or lost, apart from the time limit and a usage limit.
             */
            failed: number;
            /**
             * Format: int64
             * @description Hit the time limit of the step.
             */
            timeout: number;
            /**
             * Format: int64
             * @description Stopped, hit a usage limit or ended with the outcome `blocked`.
             */
            other: number;
        };
        RunEndingPoint: components["schemas"]["RunEndingCounts"] & {
            /**
             * Format: date-time
             * @description The start of the bucket.
             */
            start: string;
        };
        TimedOutRun: {
            /** Format: uuid */
            run_id: string;
            /** Format: uuid */
            session_id: string;
            /**
             * Format: int64
             * @description `null` for a run without a task.
             */
            task_number: number | null;
            task_title: string | null;
            /** @description As in the group `step` of the activity. */
            step_key: string;
            step_name: string;
            /** Format: uuid */
            runner_id: string;
            runner_name: string;
            /** Format: date-time */
            ended_at: string;
            /**
             * Format: double
             * @description How long the run was live.
             */
            run_seconds: number;
        };
        RunEndings: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @enum {string} */
            bucket: "5m" | "15m" | "1h" | "6h" | "1d";
            points: components["schemas"]["RunEndingPoint"][];
            totals: components["schemas"]["RunEndingCounts"];
            /** @description The newest runs that hit their time limit, at most 20. `totals.timeout` counts them all. */
            timeouts: components["schemas"]["TimedOutRun"][];
        };
        /**
         * @description `agent_type` is the agent program.
         * @enum {string}
         */
        StatisticsGroupBy: "step" | "project" | "agent_type" | "model";
        /** @enum {string} */
        StatisticsMetric: "returned" | "not_first_pass" | "rounds" | "failed" | "repeated" | "check_failed" | "check_repeated" | "finding";
        /**
         * @description `finding` and `conflict` are what an agent step said, `red_check`, `conflict` and `other` what a check
         *     step saw. `not_recorded` is a return of an agent step that gave no reason.
         * @enum {string}
         */
        ReturnReason: "finding" | "red_check" | "conflict" | "other" | "not_recorded";
        ReturnCounts: {
            /** Format: int64 */
            total: number;
            /** Format: int64 */
            finding: number;
            /** Format: int64 */
            red_check: number;
            /** Format: int64 */
            conflict: number;
            /** Format: int64 */
            other: number;
            /** Format: int64 */
            not_recorded: number;
        };
        /**
         * @description The first result of each task at each step that can send back, without results `blocked`. It passed
         *     when it was no return.
         */
        StepFirstPass: {
            /** Format: int64 */
            cases: number;
            /** Format: int64 */
            passed: number;
            /**
             * Format: double
             * @description `passed` of `cases`, 0 to 1.
             */
            share: number | null;
        };
        /**
         * @description The tasks that became `done` in the range and have a result of a step that can send back. The rounds of a
         *     task are 1 plus its returns over its whole life.
         */
        TaskRoundSummary: {
            /** Format: int64 */
            tasks: number;
            /**
             * Format: int64
             * @description The tasks with exactly one round.
             */
            first_pass: number;
            /** Format: double */
            first_pass_share: number | null;
            /**
             * Format: double
             * @description The median of the rounds.
             */
            median: number | null;
            /**
             * Format: double
             * @description The 90th percentile of the rounds, by nearest rank.
             */
            slowest_tenth: number | null;
        };
        RepeatCost: {
            /** Format: int64 */
            runs: number;
            /** Format: double */
            run_seconds: number;
            /**
             * Format: double
             * @description Of the run time of all runs.
             */
            run_seconds_share: number | null;
            /**
             * Format: int64
             * @description How many of `runs` stored usage.
             */
            runs_with_usage: number;
            /**
             * Format: double
             * @description At list price, of the runs with usage.
             */
            cost_usd: number;
            /**
             * Format: double
             * @description Of the cost of all runs with usage.
             */
            cost_share: number | null;
        };
        /**
         * @description Every run of a step of a task after the first run of that step. `after_failure` when the run before it did
         *     not succeed or ended `blocked`, else `another_round`.
         */
        RepeatCosts: {
            total: components["schemas"]["RepeatCost"];
            another_round: components["schemas"]["RepeatCost"];
            after_failure: components["schemas"]["RepeatCost"];
        };
        StatisticsNumbers: {
            /** @description Automatic pre-review returns separate from agent results. */
            automatic_returns?: number;
            returns: components["schemas"]["ReturnCounts"];
            first_pass: components["schemas"]["StepFirstPass"];
            /** @description `null` in the groups of the split by `step`: a task has no single step. */
            rounds: components["schemas"]["TaskRoundSummary"] | null;
            /**
             * Format: int64
             * @description The runs that ended in the range.
             */
            runs: number;
            /** Format: int64 */
            runs_with_usage: number;
            /**
             * Format: int64
             * @description Ended as `failed`, `stopped` or `lost`.
             */
            failed_runs: number;
            /** Format: double */
            failed_share: number | null;
            repeated: components["schemas"]["RepeatCosts"];
        };
        StatisticsGroup: components["schemas"]["StatisticsNumbers"] & {
            /** @description The step key, the ID of the project, the program or the model. `@none` when there is none. */
            key: string;
            /** @description The name of the step or of the project, else the key. Empty for `@none`. */
            label: string;
        };
        /** @enum {string} */
        FailureReason: "exit_code" | "no_result" | "invalid_result" | "timeout" | "usage_limit" | "runner_error" | "stopped" | "lost" | "unknown";
        FailureReasonCount: {
            reason: components["schemas"]["FailureReason"];
            /** Format: int64 */
            runs: number;
        };
        FailureRunnerCount: {
            /** Format: uuid */
            runner_id: string;
            name: string;
            /** Format: int64 */
            runs: number;
        };
        CheckCount: {
            name: string;
            /**
             * Format: int64
             * @description Finished check steps that named it as red.
             */
            failed: number;
            /**
             * Format: int64
             * @description Finished check steps in which it failed first and passed on the repeat.
             */
            passed_on_repeat: number;
        };
        /** @description The tasks that agents filed in the range. Rejected means `canceled`. */
        FindingCounts: {
            /** Format: int64 */
            filed: number;
            /** Format: int64 */
            open: number;
            /** Format: int64 */
            done: number;
            rejected: {
                /** Format: int64 */
                total: number;
                /** Format: int64 */
                duplicate: number;
                /** Format: int64 */
                not_wanted: number;
                /** Format: int64 */
                not_recorded: number;
            };
            /**
             * Format: double
             * @description Of the ended ones, `done` and rejected.
             */
            rejected_share: number | null;
        };
        RunStatistics: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            group_by: components["schemas"]["StatisticsGroupBy"];
            totals: components["schemas"]["StatisticsNumbers"];
            groups: components["schemas"]["StatisticsGroup"][];
            failures: {
                by_reason: components["schemas"]["FailureReasonCount"][];
                by_runner: components["schemas"]["FailureRunnerCount"][];
            };
            /** @description The checks that failed or passed on the repeat most often. */
            checks: components["schemas"]["CheckCount"][];
            /** @description `null` with `account` or `runner`: a filed task has neither. */
            findings: components["schemas"]["FindingCounts"] | null;
        };
        StatisticsTask: {
            /** Format: uuid */
            id: string;
            /** Format: int64 */
            number: number;
            title: string;
            state: components["schemas"]["TaskState"];
            /** Format: uuid */
            project_id: string;
            project_name: string;
            /**
             * Format: int64
             * @description The cases of this task. For `rounds` its rounds.
             */
            count: number;
            /**
             * Format: date-time
             * @description The time of its newest case.
             */
            last_at: string;
        };
        StatisticsTaskList: {
            items: components["schemas"]["StatisticsTask"][];
            /**
             * Format: int64
             * @description The number that was asked for: the cases, for `rounds` the tasks.
             */
            total: number;
            /**
             * Format: int64
             * @description The tasks with a case, also those the list leaves out.
             */
            tasks: number;
        };
        TaskReturn: {
            /** Format: date-time */
            at: string;
            /** @description The step that sent the task back. */
            step_key: string;
            step_name: string;
            target_step_key: string;
            target_step_name: string;
            reason: components["schemas"]["ReturnReason"];
            red_checks: string[];
            /** Format: uuid */
            comment_id: string;
        };
        TaskRounds: {
            /**
             * Format: int64
             * @example 1
             */
            rounds: number;
            returns: components["schemas"]["TaskReturn"][];
        };
        UsageSeriesPoint: components["schemas"]["UsageSums"] & {
            /**
             * Format: date-time
             * @description The start of the bucket.
             */
            start: string;
            /** @description As in the report. `null` without a group. */
            key: string | null;
            label: string | null;
            /**
             * @description The model family. Group `model`: the family from the model catalog of the server, `null` for a model
             *     that is not in it and for an empty model. Groups `account` and `provider`: the family of the provider
             *     account. Group `agent_type`: the family of the agent program, `null` for `opencode`, which takes any
             *     provider. `null` for every other group and without a group.
             */
            family: components["schemas"]["ProviderFamily"] | null;
            /**
             * Format: int64
             * @description The tasks whose pull request was merged in the row, see `UsageReport`. Set without a group and for group
             *     `project`, `null` for the other groups, because a merged pull request has no single account, model or
             *     step.
             */
            merged_pull_requests: number | null;
            /**
             * @description The changes of the merged tasks of the row, see `UsageMergedChanges`. A task is in the row of its
             *     last merge with line counts. Set and `null` as `merged_pull_requests`.
             */
            merged_changes: components["schemas"]["UsageMergedChanges"] | null;
        };
        UsageSeries: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** @enum {string} */
            bucket: "1m" | "5m" | "15m" | "1h" | "6h" | "1d";
            group_by?: components["schemas"]["UsageGroupBy"] | null;
            points: components["schemas"]["UsageSeriesPoint"][];
            totals: components["schemas"]["UsageSums"];
            /** @description The sums of each key over the whole range, most tokens first, then by key. Empty without `group_by`. */
            groups: components["schemas"]["UsageGroup"][];
            /** @description The period before. `null` with `group_by`. The change of the cache share is the share of the range less the share of this period, in percentage points. */
            previous: components["schemas"]["UsagePreviousRange"] | null;
            /** @description `null` with `group_by`. */
            averages: components["schemas"]["UsageAverages"] | null;
            /** @description `null` with `group_by`. */
            failed_or_repeated: components["schemas"]["UsageFailedRuns"] | null;
            /**
             * Format: int64
             * @description The tasks whose pull request was merged in the range, after the filters. A merge is a finished check
             *     with outcome `ok` and action `merge_pull_request` or `wait_for_merge`, counted at its `finished_at`,
             *     once per task and day or bucket. With `account` set, a merge counts only when the task had an ended run
             *     on that account.
             */
            merged_pull_requests: number;
            merged_changes: components["schemas"]["UsageMergedChanges"];
        };
        StepUsage: {
            step_key: string;
            step_name: string;
            /**
             * Format: int64
             * @description The runs of the step that are alive now. They add nothing to the sums yet.
             */
            live_runs: number;
            sums: components["schemas"]["UsageSums"];
            /** @description The size of the briefs of the ended runs. `null` when no run has a known size. */
            brief?: components["schemas"]["StepBrief"] | null;
        };
        StepBrief: {
            /**
             * Format: int64
             * @description The ended runs with a known size.
             * @example 3
             */
            runs: number;
            /**
             * Format: int64
             * @example 40960
             */
            average_bytes: number;
            /**
             * Format: int64
             * @example 49152
             */
            largest_bytes: number;
        };
        TaskRunNames: {
            /**
             * Format: int64
             * @description The ended runs with a known value.
             * @example 4
             */
            runs: number;
            /**
             * @description Every name of these runs once, sorted.
             * @example [
             *       "skills@example-market"
             *     ]
             */
            names: string[];
        };
        /** @description The usage of the runs of one task that ended. `runs` counts every run that ended, with or without usage. */
        TaskUsage: {
            limits_effective?: components["schemas"]["TaskLimitsEffective"];
            total: components["schemas"]["UsageSums"];
            /** @description In the order of the first run. */
            steps: components["schemas"]["StepUsage"][];
            /** @description The plugins of the ended runs, without versions. `null` when no run has a known value. */
            plugins?: components["schemas"]["TaskRunNames"] | null;
            /** @description The skills the ended runs used. `null` when no run has a known value. */
            skills?: components["schemas"]["TaskRunNames"] | null;
        };
        /**
         * @description The limits of a task. A task that reaches one stops at the next step boundary with the attention reason
         *     `limit_reached`. The cost is the estimate at list price and counts only runs that report usage.
         *     On a task, `null` means "use the default of the settings". In the settings, `null` means no limit except for tokens, which inherit 9000000. Zero disables a token limit.
         */
        TaskLimits: {
            /** Format: int64 */
            tokens?: number | null;
            /**
             * Format: double
             * @example 5
             */
            cost_usd: number | null;
            /**
             * @description The agent runs of the task, failed ones included.
             * @example 12
             */
            runs: number | null;
            /**
             * @description The time between start and end of the runs of the task.
             * @example 7200
             */
            run_seconds: number | null;
        };
        /** @description The limits that apply to a task now, with what the task used. */
        TaskLimitsEffective: {
            /** Format: int64 */
            tokens?: number | null;
            /** Format: int64 */
            used_tokens?: number | null;
            reached?: string;
            /** Format: double */
            cost_usd: number | null;
            runs: number | null;
            run_seconds: number | null;
            /** Format: double */
            used_cost_usd: number;
            /** Format: int64 */
            used_runs: number;
            /** Format: int64 */
            used_run_seconds: number;
        };
        Scheduler: {
            paused: boolean;
            agent_types: components["schemas"]["AgentTypeState"][];
            limit_pauses: components["schemas"]["LimitPause"][];
            budget_stops: components["schemas"]["BudgetStop"][];
            /** @description Tasks that wait for a free slot. */
            waiting: number;
            /** @description Active tasks with a running run or check. Runs without a task do not count. */
            running_tasks: number;
        };
        RunBlockerList: {
            items: components["schemas"]["RunBlocker"][];
        };
        /**
         * @description `billing_unknown`: an account on a runner has unknown billing. `api_without_budget`: an account is
         *     billed by API and has no budget. `capacity_without_account`: a capacity has no account.
         *     `runner_not_ready`: the host of a runner cannot prepare runs. `runner_outdated`: the server refuses
         *     the runner because it is older. `runner_disconnected`: a runner that takes work has had no connection
         *     for 10 minutes.
         * @enum {string}
         */
        RunBlockerKind: "billing_unknown" | "api_without_budget" | "capacity_without_account" | "runner_not_ready" | "runner_outdated" | "runner_disconnected";
        RunBlocker: {
            kind: components["schemas"]["RunBlockerKind"];
            /** @description The account, for `billing_unknown` and `api_without_budget`. */
            account?: string;
            /**
             * Format: uuid
             * @description The runner, for the kinds about one.
             */
            runner_id?: string;
            /** @description The name of the runner. */
            runner_name?: string;
            agent_type?: components["schemas"]["AgentType"];
            not_ready?: components["schemas"]["RunnerNotReady"];
            /** @description The version of an outdated runner, empty when it sent none. */
            version?: string;
            /**
             * Format: date-time
             * @description When the runner was seen last. Present only for `runner_disconnected`.
             */
            since?: string;
        };
        SchedulerUpdate: {
            paused: boolean;
        };
        PushConfig: {
            /** @description The VAPID public key, base64url. */
            public_key: string;
        };
        PushKeys: {
            p256dh: string;
            auth: string;
        };
        PushSubscriptionCreate: {
            /** Format: uri */
            endpoint: string;
            keys: components["schemas"]["PushKeys"];
            /**
             * @description The locale of the web app. The service worker uses it for the text and the link.
             * @example de-DE
             */
            locale: string;
        };
        PushSubscription: {
            /** Format: uuid */
            id: string;
            /** Format: date-time */
            created_at: string;
        };
        /** @description The JSON body of a web push. The service worker builds the text from `reason` in the locale of the subscription. */
        PushPayload: {
            /**
             * Format: uuid
             * @description Absent for `runner_not_ready`, `runner_disconnected` and `rental`, and for `secret_caught` of a run and `proposal` of an action without a task.
             */
            task_id?: string;
            /** @description Absent when `task_id` is. */
            task_number?: number;
            /** @description The title of the task, or for `runner_not_ready` and `runner_disconnected` the name of the runner, or for `rental` the name of the rental. Empty for `secret_caught` of a run and for `proposal` of an action without a task. */
            title: string;
            reason: components["schemas"]["NotificationReason"];
            /**
             * Format: uuid
             * @description Present only for `runner_not_ready` and `runner_disconnected`.
             */
            runner_id?: string;
            /**
             * Format: date-time
             * @description When the runner was seen last. Present only for `runner_disconnected`.
             */
            since?: string;
            cause?: components["schemas"]["RunnerNotReadyCause"];
            rental?: components["schemas"]["RentalNotice"];
            locale: string;
            secret?: components["schemas"]["NotificationSecret"];
            orchestrator?: components["schemas"]["NotificationOrchestrator"];
            level?: components["schemas"]["NotificationLevel"];
            /** @description Present only for the reason `grouped`: how many notifications the push stands for. `title` is then the title of one of them, and `task_id`, `task_number`, `runner_id`, `since`, `cause` and `rental` are absent. */
            count?: number;
        };
        /** @description The webhook of a user, without its secret. */
        Webhook: {
            /** @example https://example.com/hooks/windkraft */
            url: string;
            enabled: boolean;
            /** Format: date-time */
            created_at: string;
            /** @description The latest delivery to this webhook, or `null` while there is none. */
            last_delivery: components["schemas"]["WebhookDelivery"] | null;
        };
        WebhookDelivery: {
            /**
             * @description `pending`: not sent yet, or a retry is due after an error (then `error` is set). `delivered`. `failed`: no more tries.
             * @enum {string}
             */
            status: "pending" | "delivered" | "failed";
            /**
             * Format: date-time
             * @description When the delivery was made, or tried the last time.
             */
            at: string;
            /** @description A short text such as `status 503`. It never names the URL. */
            error: string | null;
        };
        WebhookPut: {
            /** @example https://example.com/hooks/windkraft */
            url: string;
            enabled: boolean;
        };
        WebhookSaved: components["schemas"]["Webhook"] & {
            /** @description The secret, only in the answer to the call that created the webhook. Shown once. */
            secret?: string | null;
        };
        WebhookSecret: {
            /** @description 32 random bytes, base64url. Shown once. A receiver checks the signature header with it. */
            secret: string;
        };
        /**
         * @description The JSON body of a call to the webhook of a user. The call is a POST with
         *     `Content-Type: application/json`, `User-Agent: windkraft-notify`,
         *     `X-Windkraft-Delivery` (the ID of the delivery, the same for every try)
         *     and `X-Windkraft-Signature` (`sha256=` and the hex HMAC-SHA256 of the body
         *     under the secret). A delivery arrives at least once: drop a repeated
         *     `X-Windkraft-Delivery`.
         */
        NotificationWebhookPayload: {
            /**
             * Format: uuid
             * @description The ID of the notification.
             */
            id: string;
            /** @enum {string} */
            event: "task.needs_person" | "task.done";
            /**
             * @description Why a person is needed. `null` for `task.done`. `secret_caught` comes with the event `task.needs_person`, also for a run without a task. `proposal` comes with the same event, also for an action without a task. `default_branch_red` comes with `task.needs_person` and the repair task. `orchestrator_not_reacting` comes with the same event and no task.
             * @enum {string|null}
             */
            reason: "human_step" | "needs_attention" | "secret_caught" | "proposal" | "default_branch_red" | "orchestrator_not_reacting" | null;
            /**
             * @description How urgent the item is, see `NotificationLevel`. `null` for `task.done`. The webhook is called at once for every level.
             * @enum {string|null}
             */
            level: "normal" | "important" | "urgent" | null;
            /** @description Set for `secret_caught`, `null` otherwise. */
            secret: components["schemas"]["NotificationSecret"] | null;
            /** @description Set for `orchestrator_not_reacting`, `null` otherwise. */
            orchestrator: components["schemas"]["NotificationOrchestrator"] | null;
            /** @description `null` for `secret_caught` of a run without a task, such as a turn of the orchestrator, and for `proposal` of an action without a task. */
            task: {
                /** Format: uuid */
                id: string;
                /** Format: int64 */
                number: number;
                /** Format: uuid */
                project_id: string;
                title: string;
            } | null;
            /** Format: date-time */
            occurred_at: string;
        };
        HostCreate: {
            /** @example build-01 */
            name: string;
        };
        HostUpdate: {
            name: string;
        };
        HostCommandCreate: {
            /**
             * @description How long the command is valid.
             * @default 3600
             */
            expires_in_seconds: number;
        };
        HostCommand: {
            /**
             * @description It holds a token that works once.
             * @example curl -fsSL https://windkraft.example.com/v1/host-install | sudo sh -s -- --token wke_...
             */
            command: string;
            /**
             * @description The token of the command alone, for the option `--token-stdin` of the script. It works once.
             * @example wke_...
             */
            token: string;
            /** Format: date-time */
            expires_at: string;
        };
        HostEnrollment: {
            /** Format: uuid */
            host_id: string;
            /** @description The lasting token of the service, which starts with `wkh_`. */
            token: string;
        };
        /**
         * @description Where the signing key comes from. `generate`: the server makes an ed25519 key. `paste`: the person sends a private key.
         * @enum {string}
         */
        HostKeySource: "generate" | "paste";
        Host: {
            /** Format: uuid */
            id: string;
            name: string;
            /** @description Whether the service of the machine is connected. Always `false` until the command of the host ran on the machine. */
            connected: boolean;
            /**
             * Format: date-time
             * @description When the service was connected last.
             */
            last_seen_at?: string | null;
            /** @description The version of the service on the machine. */
            service_version?: string | null;
            /** Format: uuid */
            runner_id?: string | null;
            /** @description Windkraft has successfully set up this host. */
            setup_succeeded?: boolean;
            /** @description The platform of the runner of the host, as that runner reported it when it connected last. `null` without a runner, or when the runner did not say it. */
            platform?: components["schemas"]["RunnerPlatform"] | null;
            last_operation?: components["schemas"]["HostOperation"] | null;
            login_state: components["schemas"]["HostLoginState"];
            /** @description Whether the runner user had a git name, an email, a signing key and a GitHub login when the last check or setup looked. `null` while nobody looked. */
            has_login?: boolean | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        /**
         * @description `none`: the server has written no login to this host. `current`: the host has the last change of the
         *     stored login and its plugins. `outdated`: it has not.
         * @enum {string}
         */
        HostLoginState: "none" | "current" | "outdated";
        /** @enum {string} */
        RunnerLoginField: "git_name" | "git_email" | "gh_token" | "signing_key";
        RunnerLogin: {
            git_name?: string | null;
            git_email?: string | null;
            /** @description Whether a GitHub token is stored. The token is never returned. */
            gh_token_set: boolean;
            /** @description The public part of the signing key. Add it to GitHub as a signing key. */
            signing_public_key?: string | null;
            /** @description Plugins for Claude Code, Codex and Antigravity on each host. */
            plugins: components["schemas"]["HostSetupPlugin"][];
            /**
             * Format: date-time
             * @description `null` while the store was never changed.
             */
            updated_at?: string | null;
        };
        RunnerLoginUpdate: {
            git_name?: string;
            git_email?: string;
            gh_token?: string;
            signing_key_source?: components["schemas"]["HostKeySource"];
            /** @description OpenSSH private key without a passphrase, with `signing_key_source` `paste`. */
            signing_key?: string;
            /** @description The new list. An empty list removes the plugins the server installed from it. */
            plugins?: components["schemas"]["HostSetupPlugin"][];
            /** @description Fields to clear. The hosts then remove them. */
            clear?: components["schemas"]["RunnerLoginField"][];
        };
        HostList: {
            items: components["schemas"]["Host"][];
            next_cursor: string | null;
        };
        /** @enum {string} */
        HostOperationKind: "check" | "setup" | "update" | "remove" | "logins";
        HostOperationStart: {
            kind: components["schemas"]["HostOperationKind"];
            /** @description The form of a setup. Required when `kind` is `setup`, refused otherwise. */
            setup?: components["schemas"]["HostSetup"];
        };
        /** @description The agent programs the setup installs. Each one is a choice, also none. */
        HostSetupAgents: {
            /**
             * @description Claude Code. A missing value means yes, so an older setup keeps its meaning.
             * @default true
             */
            claude: boolean;
            /** @default false */
            codex: boolean;
            /** @default false */
            antigravity: boolean;
        };
        HostSetupPlugin: {
            /** @example ostendorf-cloud/skills */
            marketplace: string;
            /**
             * @description A tag or a full commit of the marketplace, never a branch. Without it the plugin follows the default branch of its repository. A commit is refused for a plugin from another repository unless its marketplace entry sets a `sha`.
             * @example v1.2.0
             */
            ref?: string;
            /** @example skills@ostendorf-cloud-skills */
            plugin: string;
        };
        /**
         * @description Send only `{"add_agent":"codex"}` to install or repair one program on a host already
         *     set up here. This waits for active runs and restarts the linked runner. Other settings
         *     and logins stay unchanged. Empty, mixed and unsupported choices are refused.
         *     For full setup send `agents`, for example `{"agents":{"claude":false,"codex":true}}`. The logins (`writeOnly`) go to the host on
         *     the standard input of a command. The server keeps none of the values of
         *     this form. A git login field or `plugins` that the form does not send
         *     comes from the stored login (`/runner-login`). A sent value wins for this
         *     setup, and the next change of the stored login overwrites it.
         */
        HostSetup: {
            /**
             * @description Install only this program. Send no other field.
             * @enum {string}
             */
            add_agent?: "claude" | "codex" | "antigravity";
            /** @description Without it the runner is named like the host. */
            runner_name?: string;
            /** @description The repositories the runner serves. Missing keeps the list that is on the host, an empty list removes it. A host without a list serves every repository. */
            allowed_repositories?: string[];
            agents?: components["schemas"]["HostSetupAgents"];
            /** @description 1 when missing. */
            claude_slots?: number;
            /** @description 1 when missing. */
            codex_slots?: number;
            /** @description 1 when missing. */
            antigravity_slots?: number;
            git_name?: string;
            git_email?: string;
            /** @description OpenSSH private key for git SSH signing. */
            signing_key?: string;
            gh_token?: string;
            /** @description Lines `KEY=value` for the environment of the runner service. */
            claude_env?: string;
            /** @description Lines `KEY=value` for mise, for example `GITHUB_TOKEN`. */
            mise_env?: string;
            /** @description JSON for ~/.claude/settings.json. */
            claude_settings?: string;
            /** @description JSON for ~/.claude.json. */
            claude_json?: string;
            /** @description Plugins for Claude Code, Codex and Antigravity to install instead of the stored list. Missing means the stored list, empty means none. The stored list decides again the next time the login is written to the host. */
            plugins?: components["schemas"]["HostSetupPlugin"][];
        };
        HostSignIn: {
            agent_type: components["schemas"]["AgentType"];
            /** @description The command to run on the host as the user windkraft. */
            command: string;
        };
        /** @enum {string} */
        HostOperationState: "running" | "succeeded" | "failed";
        /** @enum {string} */
        HostStepState: "pending" | "running" | "succeeded" | "failed" | "skipped";
        HostStep: {
            /**
             * @description Stable name of the step.
             * @example connect
             */
            key: string;
            state: components["schemas"]["HostStepState"];
            /** @description What happened and, on a failure, what to do. */
            message: string;
            /** Format: date-time */
            started_at?: string | null;
            /** Format: date-time */
            ended_at?: string | null;
        };
        HostOperation: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            host_id: string;
            kind: components["schemas"]["HostOperationKind"];
            state: components["schemas"]["HostOperationState"];
            steps: components["schemas"]["HostStep"][];
            /** Format: uuid */
            started_by?: string | null;
            /** Format: date-time */
            started_at: string;
            /** Format: date-time */
            ended_at?: string | null;
            /** @description After a successful setup, the command of each chosen agent to sign in on the host. */
            sign_in?: components["schemas"]["HostSignIn"][];
        };
        /**
         * @description `preparing`: nothing is bought yet. `active`: the server is bought or about to be, and the rental ends at
         *     `ends_at`. `ending`: the server takes no new work and is deleted once its work is saved. `ended`: every
         *     cloud resource is deleted.
         * @enum {string}
         */
        RentalState: "preparing" | "active" | "ending" | "ended";
        RentalOffer: {
            /** @example cpx62 */
            server_type: string;
            /** @example fsn1 */
            location: string;
            /** @example 4 */
            hours: number;
            /** @example 16 */
            cores: number;
            /**
             * Format: double
             * @example 32
             */
            memory_gb: number;
            /** @example EUR */
            currency: string;
            /**
             * Format: double
             * @description Gross.
             */
            server_price_hourly: number;
            /**
             * Format: double
             * @description Gross. Hetzner bills at most this much for a month.
             */
            server_price_monthly: number;
            /**
             * Format: double
             * @description Gross, for the primary IPv4 address of the server.
             */
            ipv4_price_hourly: number;
            /**
             * Format: double
             * @description Gross.
             */
            ipv4_price_monthly: number;
            /**
             * Format: double
             * @description What the hours cost at most when the server ends on time. Each further started hour costs the hourly prices again.
             */
            highest_cost: number;
        };
        RentalCreate: {
            /**
             * @description The name of the rental, of its host and of the cloud server.
             * @example burst-1
             */
            name: string;
            /** @example cpx62 */
            server_type: string;
            /** @example fsn1 */
            location: string;
            /** @example 4 */
            hours: number;
            /** @description The slots the command sets once the sign-in of an account works. Until then the runner has none. */
            slots: components["schemas"]["RunnerCapacity"][];
            /**
             * @description The priority of the runner.
             * @example -10
             */
            priority: number;
        };
        RentalProjectConfirm: {
            /**
             * Format: int64
             * @example 1234567
             */
            firewall_id: number;
        };
        RentalStop: {
            /**
             * @description Stops the live runs of the runner instead of waiting for them.
             * @default false
             */
            stop_runs: boolean;
        };
        RentalTask: {
            /** Format: uuid */
            id: string;
            number: number;
            title: string;
        };
        Rental: {
            /** Format: uuid */
            id: string;
            name: string;
            state: components["schemas"]["RentalState"];
            /** Format: uuid */
            host_id: string | null;
            /** Format: uuid */
            runner_id: string | null;
            server_type: string;
            location: string;
            hours: number;
            slots: components["schemas"]["RunnerCapacity"][];
            priority: number;
            /** Format: date-time */
            created_at: string;
            /**
             * Format: date-time
             * @description When the rental ends by itself. `null` while it is `preparing`.
             */
            ends_at: string | null;
            /**
             * Format: date-time
             * @description When Hetzner created the server. `null` while Windkraft has not seen it.
             */
            server_created_at: string | null;
            /** Format: date-time */
            ended_at: string | null;
            /**
             * Format: double
             * @description Gross, for the server and its primary IPv4 address.
             */
            price_hourly: number;
            currency: string;
            /**
             * Format: double
             * @description The started hours of the server so far times the hourly price, at most the monthly price.
             */
            cost: number;
            /** @description The tasks with a live run on the runner. */
            running_tasks: components["schemas"]["RentalTask"][];
            /** @description A sentence that says what holds the end up. */
            waiting_for: string | null;
            /** @description The Runners page of the web app, where Codex is signed in. `null` when the server has no address of a web app. */
            runners_url: string | null;
        };
        RentalList: {
            items: components["schemas"]["Rental"][];
            next_cursor: string | null;
        };
        /**
         * @description `github`: the issues of one repository, through a GitHub App. `linear`:
         *     the issues of one team, through an API key.
         * @enum {string}
         */
        SourceKind: "github" | "linear";
        /**
         * @description `waiting`: a person decides. `started`: a task exists. `ignored`: nobody
         *     works on it, also an issue that was closed while it waited.
         * @enum {string}
         */
        IncomingState: "waiting" | "started" | "ignored";
        Source: {
            /** Format: uuid */
            id: string;
            kind: components["schemas"]["SourceKind"];
            name: string;
            /**
             * @description `owner/repo` of a GitHub source, otherwise `null`.
             * @example octo/repo
             */
            repository: string | null;
            /** @description The Linear team of a Linear source. */
            team_id: string | null;
            /** @description The Linear project the source is narrowed to, if any. */
            linear_project_id: string | null;
            /**
             * Format: uuid
             * @description The project that tasks of this source go to.
             */
            project_id: string;
            start_labels: string[];
            /** @description GitHub logins or Linear emails. */
            start_authors: string[];
            enabled: boolean;
            /** Format: date-time */
            reconciled_at: string | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        /**
         * @description A GitHub source needs `repository`. A Linear source needs `team_id` and
         *     may name `linear_project_id`. A GitHub source without `project_id` goes
         *     to the project with the same repository.
         */
        SourceCreate: {
            kind: components["schemas"]["SourceKind"];
            name: string;
            /** @example octo/repo */
            repository?: string;
            team_id?: string;
            linear_project_id?: string;
            /** Format: uuid */
            project_id?: string;
            start_labels?: string[];
            start_authors?: string[];
            /** @default true */
            enabled: boolean;
        };
        SourceUpdate: {
            name?: string;
            repository?: string;
            team_id?: string;
            /** @description An empty string takes the narrowing to one project away. Omitting the field keeps it. */
            linear_project_id?: string;
            /** Format: uuid */
            project_id?: string;
            start_labels?: string[];
            start_authors?: string[];
            enabled?: boolean;
        };
        SourceList: {
            items: components["schemas"]["Source"][];
            next_cursor: string | null;
            /** @description The kinds this installation has credentials for. */
            available_kinds: components["schemas"]["SourceKind"][];
        };
        /** @description One issue of a source. The text is untrusted data. A client shows it as plain text. */
        IncomingItem: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            source_id: string;
            source_name: string;
            kind: components["schemas"]["SourceKind"];
            /** @example ENG-12 */
            number_label: string;
            url: string;
            title: string;
            body: string;
            author: string;
            labels: string[];
            state: components["schemas"]["IncomingState"];
            /** Format: uuid */
            task_id: string | null;
            /** Format: uuid */
            decided_by_user_id: string | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        IncomingItemList: {
            items: components["schemas"]["IncomingItem"][];
            next_cursor: string | null;
            /** @description How many items wait for a person, whatever the filter. */
            waiting_count: number;
        };
        Event: {
            /**
             * Format: uuid
             * @description The ID of the object that changed.
             */
            id: string;
            /** Format: uuid */
            task_id?: string | null;
            /** Format: uuid */
            project_id?: string | null;
        };
        /**
         * @description `tool`: Windkraft itself. `prompt`: the prompt of a workflow step.
         *     `skill`: a convention skill the agents load.
         * @enum {string}
         */
        SuggestionTarget: "tool" | "prompt" | "skill";
        Suggestion: {
            target: components["schemas"]["SuggestionTarget"];
            title: string;
            /** @description What to change and what was observed that speaks for it. */
            description: string;
        };
        Settings: {
            /** @description Zero or 4000 through 128000 characters. */
            command_output_chars?: number | null;
            /** Format: int64 */
            run_warning_tokens?: number | null;
            /** Format: int64 */
            run_stop_tokens?: number | null;
            /** @description The default limits of every task. A replace without it keeps the current ones. */
            task_limits?: components["schemas"]["TaskLimits"];
            /** @description A step marked independent never runs on a model family that wrote on the task. */
            independent_family: boolean;
            /**
             * Format: uuid
             * @description The project whose decision records bind every project, or `null`.
             */
            decisions_project?: string | null;
            suggestion_projects: components["schemas"]["SuggestionProjects"];
            /**
             * @description What runs a step that has no `run` of its own. `null`: no default, so such a step takes any signed-in
             *     account of any provider. Replacing the settings keeps the current value when the field is missing.
             */
            default_run?: components["schemas"]["RunChoice"] | null;
            /**
             * @description The models that give their view when a person asks several models about a task. They also give it by
             *     themselves on each new text of a concept, before a person approves it: every approval that only a
             *     signed-in person gives starts such a round. Empty: none are set, so a request must name them and no
             *     round starts by itself. Otherwise 2 to 5 different choices: one alone is `too_short`,
             *     two equal ones are `not_unique`. Replacing the settings keeps the current list when the field is
             *     missing, and `[]` empties it.
             */
            opinion_runs?: components["schemas"]["RunChoice"][];
            /**
             * @description The weekly usage review, which is off until a person switches it on. Replacing the settings keeps
             *     the current value when the field is missing.
             */
            usage_review?: components["schemas"]["UsageReviewSettings"];
        };
        /** @description The project that receives the suggestions of a target. `null` keeps them as comments only. */
        SuggestionProjects: {
            /** Format: uuid */
            tool: string | null;
            /** Format: uuid */
            prompt: string | null;
            /** Format: uuid */
            skill: string | null;
        };
        /** @description The fields of the settings to change. A missing field keeps its value. */
        SettingsWrite: {
            /** @description Zero or 4000 through 128000 characters. */
            command_output_chars?: number | null;
            /** Format: int64 */
            run_warning_tokens?: number | null;
            /** Format: int64 */
            run_stop_tokens?: number | null;
            /** @description The default limits of every task. */
            task_limits?: components["schemas"]["TaskLimits"];
            /** @description A step marked independent never runs on a model family that wrote on the task. */
            independent_family?: boolean;
            /**
             * Format: uuid
             * @description The project whose decision records bind every project, or `null` for none. The project must exist
             *     and must not be archived.
             */
            decisions_project?: string | null;
            suggestion_projects?: components["schemas"]["SuggestionProjects"];
            /**
             * @description What runs a step that has no `run` of its own. `null`: no default, so such a step takes any signed-in
             *     account of any provider.
             */
            default_run?: components["schemas"]["RunChoice"] | null;
            /**
             * @description The models that give their view when a person asks several models about a task, and on each new text of
             *     a concept. `[]` empties the list. Otherwise 2 to 5 different choices.
             */
            opinion_runs?: components["schemas"]["RunChoice"][];
            /** @description The weekly usage review, which is off until a person switches it on. The object replaces the current one. */
            usage_review?: components["schemas"]["UsageReviewSettings"];
        };
        NewTask: {
            title: string;
            description?: string;
            priority?: components["schemas"]["Priority"];
            /**
             * @description The repository URL of the project to create the task in, as the brief
             *     lists it under "Other repositories", or the repository of the own
             *     project. Missing means the project of the task.
             */
            project?: string;
            /** @description Numbers of tasks the new task depends on. The number of the current task is allowed. */
            blocked_by?: number[];
            /** @description Positions in `new_tasks`, counted from 0, of the new tasks this one depends on. */
            blocked_by_new?: number[];
        };
        /** @description An existing task that an agent found again. */
        TaskReport: {
            /** @example 42 */
            task_number: number;
            /** @description Markdown. What the task does not say yet. Becomes a comment on it. */
            facts?: string;
        };
        /**
         * @description What an agent writes at the end of a step. The server validates it. A
         *     missing or invalid result fails the run.
         */
        AgentResult: {
            /**
             * @description One of the outcome keys of the step, or `blocked`.
             * @example changes_requested
             */
            outcome: string;
            /**
             * @description Markdown. Becomes a comment on the task. A comment that is empty,
             *     only whitespace or only `PLACEHOLDER`, `TODO` or `TBD` fails the
             *     run. Case and a trailing `.`, `!` or `…` do not count.
             */
            comment: string;
            /**
             * @description Why the step sends the task back: `conflict` when the return only asks for a rebase onto the default
             *     branch or for a conflict with it to be resolved, `finding` for everything else, also when both apply.
             *     Stored only for an outcome that leads to an earlier step. The outcome `changes_requested` that leads
             *     to an earlier step needs the field, without it the run fails with `invalid_result`. Any other value is
             *     dropped and counts as missing.
             * @enum {string}
             */
            return_reason?: "finding" | "conflict";
            /** @description Replaces the description of the task, for example with the plan. */
            description?: string;
            /** @description Kept for the next `answers` step. Dropped when the next step is another kind. */
            questions?: components["schemas"]["Question"][];
            /** @description Tasks to create in the project of the task, or in the project that `project` names, with `created_by` `agent`. */
            new_tasks?: components["schemas"]["NewTask"][];
            /**
             * @description Numbers of tasks that must be `done` before this task goes on. They
             *     are added to the task. Every result schema may name them.
             */
            blocked_by?: number[];
            /** @description See "Suggestions" in the description of the API. */
            suggestions?: components["schemas"]["Suggestion"][];
            /**
             * @description Existing tasks that the agent found again instead of filing them.
             *     See "Repeated reports". An entry that names no task that takes
             *     repeats leaves a note with its facts.
             */
            reports?: components["schemas"]["TaskReport"][];
            /**
             * @description The original of the task. Required with the outcome `duplicate` when
             *     that outcome leads to `canceled`, and the result is invalid when the
             *     named task takes no repeats. Every other outcome ignores it.
             */
            duplicate_of?: components["schemas"]["TaskReport"];
            /**
             * Format: uri
             * @description Must be a pull request of the repository of the project, or the result is invalid.
             */
            pull_request_url?: string;
            /**
             * @description A name for the branch of the task, `<type>/<short-slug>` with the type of the
             *     conventional commit of the change, for example `feat/cursor-pagination`.
             *     An agent can replace an unpushed name. The outcome `planned` needs the field while the
             *     task has its temporary branch `windkraft/<task number>` and that branch is
             *     not pushed: the result is invalid without it. The result is also invalid when the name has another
             *     form, starts with `windkraft/` or is the default branch of the project. When
             *     another task of the project has the name, the server adds `-` and four
             *     random hexadecimal characters. After a push or during unresolved confirmation, the field is
             *     ignored and a note on the task says so.
             */
            branch?: string;
        };
        RunnerRunReport: {
            /** Format: uuid */
            run_id: string;
            /**
             * @description `finished`: the runner holds a finished frame the server did not confirm yet.
             * @enum {string}
             */
            state: "running" | "finished";
        };
        RunnerHello: {
            /** @enum {string} */
            type: "hello";
            /**
             * @description Version 5 binds push confirmation to the run, branch and commit. The server closes a connection with a different version with code 4002.
             * @example 5
             */
            protocol: number;
            /** @example 0.1.0 */
            version: string;
            /** @description The agent programs found on the host. */
            agent_types: components["schemas"]["AgentType"][];
            problems: string[];
            runs: components["schemas"]["RunnerRunReport"][];
            /** @description The checks that are alive on the runner. */
            checks: string[];
            /** @description The tasks that have a workspace on the runner. */
            workspaces: string[];
            /** @description This runner checks its host itself and sends `RunnerReady`. Without it the server clears `not_ready`. */
            ready_check?: boolean;
            /**
             * @description What the runner can do beyond the protocol version. `accounts`: it can use further accounts of one
             *     program, each with a login directory of its own. `repositories`: it reports its list of repositories
             *     in `allowed_repositories`. `checked_cleanup`: it understands `keep_unpushed` of `RunnerCleanup`.
             *     `pre_review`: it compares task and target tips before a judging step.
             *     `publication_v1`: it can run Open PR without an agent and confirm each GitHub write.
             */
            features?: string[];
            /**
             * @description The repositories the runner serves, each `owner` or `owner/repository`. With the feature
             *     `repositories` and without entries it serves every repository. Without that feature the list has
             *     no meaning, and the runner gets no run of an opinion round.
             */
            allowed_repositories?: string[];
        };
        RunnerRunOffset: {
            /** Format: uuid */
            run_id: string;
            /**
             * Format: int64
             * @description The runner sends output from this offset on.
             */
            received_offset: number;
        };
        RunnerWelcome: {
            /** @enum {string} */
            type: "welcome";
            /** @example 15 */
            heartbeat_seconds: number;
            runs: components["schemas"]["RunnerRunOffset"][];
            /** @description Present while the server holds the runner not ready. It names what the runner checks. */
            not_ready?: {
                /** @description The repository that failed. Absent when none did. */
                repository_url?: string;
                /** @description The push to the repository failed. */
                push?: boolean;
            };
        };
        RunnerHeartbeat: {
            /** @enum {string} */
            type: "heartbeat";
            metrics?: components["schemas"]["RunnerMetricsSample"];
            /** @description The checks that wait for the API limit of GitHub now. An older runner does not send them, an older server ignores them. A pending check of the runner that is not listed waits no longer. */
            check_limits?: components["schemas"]["RunnerCheckLimit"][];
        };
        RunnerCheckLimit: {
            /** Format: uuid */
            check_id: string;
            /**
             * Format: date-time
             * @description The time the wait ends. The server drops an entry more than 24 hours ahead.
             */
            until: string;
            /** @description The sum of all waits of the check so far, with the one that runs now up to `until`. It extends the deadline of the check by at most 6 hours. */
            waited_seconds: number;
            /** @description The limits of the further accounts, one entry for each login. */
            account_limits?: {
                login: string;
                agent_type: components["schemas"]["AgentType"];
                limits: Record<string, never>[];
            }[];
        };
        /** @description One sample of the host of a runner. A value the runner could not read is absent, never 0. An older runner does not send `metrics`, an older server ignores it. The server drops a value outside its limits. */
        RunnerMetricsSample: {
            /** @description CPU usage of the host since the last sample. */
            cpu_percent?: number;
            /** Format: int64 */
            memory_used_bytes?: number;
            /** Format: int64 */
            memory_total_bytes?: number;
            /**
             * Format: int64
             * @description Used bytes of the volume of the workspace directory.
             */
            disk_used_bytes?: number;
            /**
             * Format: int64
             * @description Size of the volume of the workspace directory.
             */
            disk_total_bytes?: number;
            /**
             * Format: int64
             * @description Seconds since the runner process started, not the host uptime.
             */
            uptime_seconds?: number;
        };
        /**
         * @description Exactly one of `task_id` and `initiative_id` is set. A run of a task
         *     carries `task_id`, `task_number`, `branch`, `branch_pushed`, `repository_url` and `default_branch`.
         *     A run without a task, such as a turn of the orchestrator, carries `initiative_id` and none of them: the
         *     runner prepares an empty scratch directory without a repository.
         */
        RunnerStart: {
            /** @description Zero or 4000 through 128000 characters. */
            command_output_chars?: number | null;
            /** Format: int64 */
            run_warning_tokens?: number | null;
            /** Format: int64 */
            run_stop_tokens?: number | null;
            /** Format: int64 */
            task_limit_tokens?: number | null;
            /** @enum {string} */
            type: "start";
            /** Format: uuid */
            run_id: string;
            /**
             * Format: int64
             * @description The lease of the task for this run. The runner echoes it in `started`, `finished` and `confirm`. The server drops a frame with a lower number.
             */
            lease: number;
            /** Format: uuid */
            session_id: string;
            /** Format: uuid */
            task_id?: string;
            task_number?: number;
            /** @description The branch of the task. The runner checks it out and deletes it with the workspace. */
            branch?: string;
            /** @description The task reported a successful push. */
            branch_pushed?: boolean;
            /** @description A remote task branch must match this unresolved push exactly. */
            pending_push_commit?: string;
            /**
             * Format: uuid
             * @description The key of the scratch directory of a run without a task. The name is from the chats of earlier releases, and runners of those releases read it.
             */
            initiative_id?: string;
            step_key: components["schemas"]["StepKey"];
            /** @description The session ran before on this runner. The agent continues it. The server sets it only when the setting `WINDKRAFT_RESUME_SESSIONS` is on. */
            resume: boolean;
            /** @description The runner pushes the branch after the step. Off for a step that only reads. */
            push: boolean;
            /** @description A focused Open PR helper receives no GitHub login and may not push. Requires publication_v1. */
            publication_helper?: boolean;
            /** @description The helper may leave a local rebase for the runner to check before pushing. Requires publication_v1. */
            prepare_rebase?: boolean;
            push_rule?: components["schemas"]["PushRuleWrite"];
            repository_url?: components["schemas"]["RepositoryUrl"];
            default_branch?: string;
            /**
             * @description The value runner is reserved for Open PR on connections with publication_v1. It selects no account or model.
             * @enum {string}
             */
            agent_type: "claude" | "codex" | "opencode" | "antigravity" | "runner";
            /** @description The model to start the program with. Empty for the default of the program. */
            model: string;
            /** @description The provider account the run uses. */
            account: string;
            /** @description The login directory of the account. Absent for the default login. */
            login?: string;
            /** @description The full text of the brief. For runner publication this holds the reviewed head, diff identity, public material and approved settings as JSON. */
            brief: string;
            timeout_seconds: number;
            /** @example 200 */
            cols: number;
            /** @example 50 */
            rows: number;
            /** @description Repositories of other projects the agent may read. The runner skips those its allow list does not permit. */
            readonly_repositories?: {
                repository_url: components["schemas"]["RepositoryUrl"];
                default_branch: string;
            }[];
            /**
             * @description Repositories whose decision records and concept the server asks for: the own one and the one
             *     of the global records. The runner reports those this run prepared with `repository_index`. A
             *     runner of an earlier release ignores the field.
             */
            index_repositories?: {
                repository_url: components["schemas"]["RepositoryUrl"];
                /** @description The commit the server holds, empty when nothing. The runner reports nothing while the default branch is there. */
                commit: string;
            }[];
        };
        /**
         * @description The decision records and the concept on the default branch of one repository, as the files are.
         *     It is the whole state: the server drops what it does not name. The server accepts the own
         *     repository of the run and the one of the global records only. A server of an earlier release
         *     ignores the frame.
         */
        RunnerRepositoryIndex: {
            /** @enum {string} */
            type: "repository_index";
            /** Format: uuid */
            run_id: string;
            repository_url: components["schemas"]["RepositoryUrl"];
            commit: string;
            files: {
                /** @description `CONCEPT.md` or `decisions/NNNN-<slug>.md`. */
                path: string;
                content: string;
            }[];
            skipped: components["schemas"]["SkippedFile"][];
        };
        /** @description A file of `decisions/`, or `CONCEPT.md`, that was not read. */
        SkippedFile: {
            path: string;
            /**
             * @description `no_front_matter`: the file does not start with front matter. `unknown_status`: the status is
             *     missing or unknown. `too_large`: over 64 KiB. `over_limit`: it did not fit the report, or the
             *     repository has more than 300 records.
             * @enum {string}
             */
            reason: "no_front_matter" | "unknown_status" | "too_large" | "over_limit";
        };
        /**
         * @description Only an `accepted` record binds.
         * @enum {string}
         */
        DecisionStatus: "proposed" | "accepted" | "superseded" | "retired";
        /** @enum {string} */
        DecisionScope: "global" | "project";
        Decision: {
            /** Format: uuid */
            id: string;
            /** @description The four digits of the file name. Two files can have the same number. */
            number: number;
            title: string;
            status: components["schemas"]["DecisionStatus"];
            scope: components["schemas"]["DecisionScope"];
            /** @description `YYYY-MM-DD`, `null` when the file names none. */
            date: string | null;
            /** @description The text of the file. */
            superseded_by: string | null;
            /** @description The text of the file. */
            retired_to: string | null;
            /** @description The first paragraph of the context, empty when there is none. */
            summary: string;
            repository_url: components["schemas"]["RepositoryUrl"];
            path: string;
            /** @description The file on GitHub at the commit that was read. */
            url: string;
        };
        DecisionDetail: components["schemas"]["Decision"] & {
            /** @description The Markdown after the front matter. */
            body: string;
        };
        DecisionList: {
            items: components["schemas"]["Decision"][];
            next_cursor: string | null;
        };
        ProjectConcept: {
            concept: string | null;
            commit: string | null;
            /** Format: date-time */
            indexed_at: string | null;
            skipped: components["schemas"]["SkippedFile"][] | null;
        };
        RunnerStarted: {
            /** @enum {string} */
            type: "started";
            /** Format: uuid */
            run_id: string;
            /**
             * Format: int64
             * @description The lease of the `start` frame.
             */
            lease?: number;
            /** @description Whether this runner collects usage for this run and watches Claude thresholds. */
            usage_enabled?: boolean;
        };
        RunnerTokenWarning: {
            /** @enum {string} */
            type: "token_warning";
            /** Format: uuid */
            run_id: string;
            /** Format: int64 */
            lease: number;
            /** Format: int64 */
            used: number;
        };
        RunnerFinished: {
            /** Format: int64 */
            warning_tokens_used?: number | null;
            stopped_by_token_limit?: boolean;
            /** @enum {string} */
            type: "finished";
            /** Format: uuid */
            run_id: string;
            /**
             * Format: int64
             * @description The lease of the `start` frame. The server drops the result of a lower lease and still confirms the frame.
             */
            lease?: number;
            /** @description `null` when the agent never started. */
            exit_code?: number | null;
            /**
             * Format: int64
             * @description The total size of the terminal output.
             */
            output_size: number;
            timed_out?: boolean;
            /** @description The run ended because of a stop frame. */
            stopped?: boolean;
            /** @description The run ended because the runner shut down or restarted, and it left no valid result. The server ends the run as `lost` and counts an interruption instead of a failure. */
            interrupted?: boolean;
            /** @description The agent stopped at a usage limit. */
            usage_limit?: boolean;
            /**
             * Format: date-time
             * @description The reset time when the agent told it. Without it the server pauses for one hour.
             */
            usage_limit_until?: string | null;
            /** @description The raw content of the result file. */
            result?: string | null;
            /** @description The branch of the task is on the remote after the run. Absent counts as pushed, so the server never changes a name it cannot be sure about. */
            pushed?: boolean;
            /** @description The exact commit the runner inspected before delivery. */
            checked_head?: string;
            /** @description Confirmed commit verified on origin. */
            verified_push?: string;
            /** @description Commits this run tried to push while the remote tip stayed unchanged. */
            failed_pushes?: string[];
            /** @description The commit of the task branch on the remote, as the runner saw it when the run ended. Absent when the branch is not on the remote or the runner could not read it. An older runner does not send it, an older server ignores it. */
            pushed_commit?: string;
            /** @description The size of the brief, the loaded plugins and the names of the used skills. Absent when all are unknown. An older runner does not send it, an older server ignores it. The server stores a value outside its limits as unknown. */
            context?: components["schemas"]["RunContext"];
            /** @description Why the runner could not start or run the agent. A frame with an `error` and no result is the failure `runner_error`. A non-empty result wins over a non-zero exit code and over an error of the runner. */
            error?: string | null;
        };
        /** @description The runner refused to start the run: its host or the repository failed the preflight, so the agent never started. It is no `finished` frame and no failed run. The server ends the run as lost, lets the task wait again and gives the runner no run for a while. */
        RunnerRefused: {
            /** @enum {string} */
            type: "refused";
            /** Format: uuid */
            run_id: string;
            /** @description What failed, in one text. */
            reason: string;
            /** @description The failure is one of the host of the runner. The server then holds the runner not ready until it sends `RunnerReady`. Without it, or with a cause the server does not know, the server gives the runner no run for a while. */
            host?: {
                cause: components["schemas"]["RunnerNotReadyCause"];
                /** @description The repository that failed. */
                repository_url?: string;
                /** @description The push to the repository failed. */
                push?: boolean;
            };
        };
        /** @description The check of the host passed. The server gives the runner runs again. */
        RunnerReady: {
            /** @enum {string} */
            type: "ready";
        };
        /** @description The runner found a secret in a text of a run and removed it, or refused to push it. It never holds the value. It is sent once per run and login. The server writes a comment on the task and, except for the token of a run, notifies a person. A server that does not know the frame ignores it. */
        RunnerSecretCaught: {
            /** @enum {string} */
            type: "secret_caught";
            /** Format: uuid */
            run_id: string;
            /** @enum {string} */
            place: "output" | "result" | "error" | "commit";
            /** @enum {string} */
            source: "github_login" | "runner_token" | "run_token" | "variable" | "pattern";
            /** @description The variable or the kind of token, or empty. */
            name: string;
        };
        RunnerFinishedAck: {
            /** @enum {string} */
            type: "finished_ack";
            /** Format: uuid */
            run_id: string;
        };
        RunnerStop: {
            /** @enum {string} */
            type: "stop";
            /** Format: uuid */
            run_id: string;
        };
        RunnerPreReview: {
            /** @enum {string} */
            type: "pre_review";
            /** Format: uuid */
            check_id: string;
            /** Format: uuid */
            task_id: string;
            /** Format: int64 */
            lease: number;
            repository_url: components["schemas"]["RepositoryUrl"];
            branch: string;
            target: string;
            timeout_seconds: number;
        };
        NumberCollision: {
            number: string;
            path: string;
            competing_path: string;
        };
        RunnerPreReviewFinished: {
            /** @enum {string} */
            type: "pre_review_finished";
            /** Format: uuid */
            check_id: string;
            /** Format: int64 */
            lease: number;
            /** @enum {string} */
            status: "clean" | "confirmed" | "indeterminate";
            task_tip: string;
            target_tip: string;
            /** @description True when the runner reports a sample of the findings. */
            truncated?: boolean;
            conflicts: string[];
            collisions: components["schemas"]["NumberCollision"][];
        };
        RunnerCheck: {
            /** @enum {string} */
            type: "check";
            /** Format: uuid */
            check_id: string;
            /**
             * Format: int64
             * @description The lease of the task for this check.
             */
            lease?: number;
            /** Format: uuid */
            task_id: string;
            action: components["schemas"]["CheckAction"];
            repository_url: components["schemas"]["RepositoryUrl"];
            /** Format: uri */
            pull_request_url: string;
            timeout_seconds: number;
        };
        /**
         * @description `timeout` and `error` move the task to `needs_attention`.
         * @enum {string}
         */
        RunnerCheckOutcome: "ok" | "failed" | "timeout" | "error";
        RunnerCheckFinished: {
            /** @enum {string} */
            type: "check_finished";
            /** Format: uuid */
            check_id: string;
            /**
             * Format: int64
             * @description The lease of the `check` frame. The server drops the answer of a lower lease.
             */
            lease?: number;
            outcome: components["schemas"]["RunnerCheckOutcome"];
            /** @description What failed, for example the names of the red checks. Becomes a comment on the task. */
            detail?: string;
            /**
             * @description The lines of the merged pull request, as GitHub counts them. Sent with `ok` of a
             *     `merge_pull_request` or `wait_for_merge` check when the runner could read them. The server drops
             *     a negative or too large count and keeps the rest of the frame.
             */
            changed_lines?: {
                /** Format: int64 */
                added: number;
                /** Format: int64 */
                removed: number;
            };
        };
        RunnerCheckRepeat: {
            /** @enum {string} */
            type: "check_repeat";
            /** Format: uuid */
            check_id: string;
            /** @description The failed checks that run again now. Empty when no repeat runs. */
            checks: string[];
        };
        RunnerCheckCancel: {
            /** @enum {string} */
            type: "check_cancel";
            /** Format: uuid */
            check_id: string;
        };
        RunnerSignInStatus: {
            /** @enum {string} */
            type: "sign_in_status";
            statuses: {
                agent_type: components["schemas"]["AgentType"];
                /** @description Absent for the default login. */
                login?: string;
                state: components["schemas"]["RunnerSignInState"];
                kind?: components["schemas"]["RunnerSignInKind"];
                /** Format: date-time */
                ends_at?: string;
                /** @description A fixed code: not_signed_in, status_failed, status_timeout or no_sign_in. */
                reason?: string;
            }[];
        };
        /** @description The server accepts the link only on a host of the vendor and the code only in the shape of a device code, such as `ABCD-EFGH1`. */
        RunnerSignInPrompt: {
            /** @enum {string} */
            type: "sign_in_prompt";
            /** Format: uuid */
            sign_in_id: string;
            url: string;
            user_code: string;
            /** Format: date-time */
            expires_at: string;
        };
        RunnerSignInFinished: {
            /** @enum {string} */
            type: "sign_in_finished";
            /** Format: uuid */
            sign_in_id: string;
            /** @enum {string} */
            outcome: "ok" | "failed" | "timeout" | "canceled";
            /** @description A fixed code, such as no_prompt, start_failed, exited or timeout. */
            reason?: string;
        };
        RunnerSignInCheck: {
            /** @enum {string} */
            type: "sign_in_check";
        };
        RunnerSignInStart: {
            /** @enum {string} */
            type: "sign_in_start";
            /** Format: uuid */
            sign_in_id: string;
            agent_type: components["schemas"]["AgentType"];
            /** @description Absent for the default login. */
            login?: string;
        };
        RunnerSignInCancel: {
            /** @enum {string} */
            type: "sign_in_cancel";
            /** Format: uuid */
            sign_in_id: string;
        };
        /** @description The runner asks whether it is still responsible before it changes something outside: a push, a pull request write or a merge. It does not act without the answer `ok`, and waits at most 30 seconds. */
        RunnerConfirm: {
            /** @enum {string} */
            type: "confirm";
            /** Format: uuid */
            confirm_id: string;
            /** Format: uuid */
            task_id: string;
            /** Format: int64 */
            lease: number;
            /** @enum {string} */
            effect: "push" | "publish" | "merge";
            /**
             * Format: uuid
             * @description Required for push and publish.
             */
            run_id?: string;
            /** @description Required for push and publish. */
            branch?: string;
            /**
             * @description The full commit ID the run intends to push or publish.
             * @example 0123456789abcdef0123456789abcdef01234567
             */
            commit?: string;
        } & ({
            /** @enum {string} */
            effect?: "push" | "publish";
        } | {
            /** @enum {string} */
            effect?: "merge";
        });
        RunnerConfirmed: {
            /** @enum {string} */
            type: "confirmed";
            /** Format: uuid */
            confirm_id: string;
            /** @description True when the task is bound to this runner, its lease is the one of the frame and its run or open check is the one that asks. A merge needs an open `merge_pull_request` check. */
            ok: boolean;
            /** @description Why not, when `ok` is false. */
            reason?: string;
        };
        RunnerCleanup: {
            /** @enum {string} */
            type: "cleanup";
            /** Format: uuid */
            task_id: string;
            task_number: number;
            /** @description The branch of the task. It is deleted with the workspace. */
            branch: string;
            /** @description The runner removes the workspace only when it holds no uncommitted or untracked file and every commit is on the remote. Otherwise it keeps it and answers with `kept`. Sent only to a runner with the feature `checked_cleanup`. */
            keep_unpushed?: boolean;
        };
        /** @description The further accounts the runner has, so it can report their sign-in state and limits. */
        RunnerAccounts: {
            /** @enum {string} */
            type: "accounts";
            accounts: {
                agent_type: components["schemas"]["AgentType"];
                login: string;
            }[];
        };
        RunnerCleanupFinished: {
            /** @enum {string} */
            type: "cleanup_finished";
            /** Format: uuid */
            task_id: string;
            /** @description After a `cleanup` with `keep_unpushed`: the runner keeps the workspace. */
            kept?: boolean;
        };
    };
    responses: {
        /** @description Only for the orchestrator. The action waits for a person, as the returned entry of the log. */
        OrchestratorProposed: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["OrchestratorLogEntry"];
            };
        };
        /** @description An error. */
        Problem: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
    };
    parameters: {
        /**
         * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
         *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
         * @example The plan covers every point of the task.
         */
        OrchestratorReason: string;
        /**
         * @description The message of a person this write answers, so that it shows under that message. It was
         *     delivered to a session outside, in this turn or an earlier one. With the token of the
         *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
         * @example 01a2a6d4-3c78-7718-8af7-000000000002
         */
        OrchestratorAnsweredMessage: string;
        OrchestratorEntryId: string;
        /**
         * @description Search words, split at white space. Every word must occur in the title or
         *     the description, as a part of a word and without regard to case. `%`, `_`
         *     and `\` are ordinary characters. When the whole text is a number, such as
         *     `1005` or `#1005`, the task with this number matches too. A blank text is
         *     no search. Tasks of every state are found unless `state` or `step_status`
         *     narrows them.
         */
        Search: string;
        /** @description Page size. */
        Limit: number;
        /** @description The `next_cursor` of the page before. */
        Cursor: string;
        SourceId: string;
        IncomingItemId: string;
        ApiTokenId: string;
        ProjectId: string;
        PriorityGroupId: string;
        WorkflowId: string;
        ProviderAccountName: string;
        RentalId: string;
        HostId: string;
        RunnerId: string;
        SignInId: string;
        MessageId: string;
        TaskId: string;
        SessionId: string;
        RunId: string;
    };
    requestBodies: never;
    headers: never;
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getInstance: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The label and its color. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Instance"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    startGithubLogin: {
        parameters: {
            query?: {
                return_to?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Redirect to GitHub. */
            302: {
                headers: {
                    Location?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    finishGithubLogin: {
        parameters: {
            query?: {
                code?: string;
                state?: string;
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Redirect to the web app. */
            302: {
                headers: {
                    Location?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    logout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Signed out. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The user. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CurrentUser"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getCurrentAPIToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The access of the personal token used for this request. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CurrentApiToken"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listAPITokens: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The tokens of the user. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ApiTokenList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createAPIToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The token name, access and lifetime in days. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ApiTokenCreate"];
            };
        };
        responses: {
            /** @description The token row and the token. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ApiTokenCreated"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteAPIToken: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                token_id: components["parameters"]["ApiTokenId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The token is revoked. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getMyNotifications: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The preferences. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NotificationPreferences"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    putMyNotifications: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The preferences. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["NotificationPreferences"];
            };
        };
        responses: {
            /** @description Preferences saved. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getMyWebhook: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The webhook. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Webhook"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    putMyWebhook: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The destination URL and whether to send notifications. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["WebhookPut"];
            };
        };
        responses: {
            /** @description The webhook, and its secret when this call created it. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WebhookSaved"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteMyWebhook: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The webhook is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    rotateMyWebhookSecret: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The new secret. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WebhookSecret"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listProjects: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                archived?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of projects. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProjectList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createProject: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The repository, default branch and settings for the new project. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectCreate"];
            };
        };
        responses: {
            /** @description The project. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getProject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    updateProject: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /** @description The project fields to change. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectUpdate"];
            };
        };
        responses: {
            /** @description The project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    listPriorityGroups: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The groups. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "items": [
                     *         {
                     *           "id": "01972f3a-8c1e-7b30-9f51-2d6f4a1c9e07",
                     *           "name": "Customer work",
                     *           "position": 1,
                     *           "project_count": 2,
                     *           "created_at": "2026-01-05T09:00:00Z",
                     *           "updated_at": "2026-01-05T09:00:00Z"
                     *         }
                     *       ]
                     *     }
                     */
                    "application/json": components["schemas"]["PriorityGroupList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createPriorityGroup: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The name of the new priority group. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "name": "Customer work"
                 *     }
                 */
                "application/json": components["schemas"]["PriorityGroupCreate"];
            };
        };
        responses: {
            /** @description The group. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01972f3a-8c1e-7b30-9f51-2d6f4a1c9e07",
                     *       "name": "Customer work",
                     *       "position": 1,
                     *       "project_count": 2,
                     *       "created_at": "2026-01-05T09:00:00Z",
                     *       "updated_at": "2026-01-05T09:00:00Z"
                     *     }
                     */
                    "application/json": components["schemas"]["PriorityGroup"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deletePriorityGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                priority_group_id: components["parameters"]["PriorityGroupId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The group is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    updatePriorityGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                priority_group_id: components["parameters"]["PriorityGroupId"];
            };
            cookie?: never;
        };
        /** @description The new name or position of the group. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "position": 1
                 *     }
                 */
                "application/json": components["schemas"]["PriorityGroupUpdate"];
            };
        };
        responses: {
            /** @description The group. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01972f3a-8c1e-7b30-9f51-2d6f4a1c9e07",
                     *       "name": "Customer work",
                     *       "position": 1,
                     *       "project_count": 2,
                     *       "created_at": "2026-01-05T09:00:00Z",
                     *       "updated_at": "2026-01-05T09:00:00Z"
                     *     }
                     */
                    "application/json": components["schemas"]["PriorityGroup"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    setProjectPriorityGroup: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        /** @description The group ID, or null to remove the project from its group. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "priority_group_id": "01972f3a-8c1e-7b30-9f51-2d6f4a1c9e07"
                 *     }
                 */
                "application/json": components["schemas"]["ProjectPriorityGroup"];
            };
        };
        responses: {
            /** @description The project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    liftMergeHold: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Project"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getProjectBoard: {
        parameters: {
            query?: {
                /**
                 * @description Search words, split at white space. Every word must occur in the title or
                 *     the description, as a part of a word and without regard to case. `%`, `_`
                 *     and `\` are ordinary characters. When the whole text is a number, such as
                 *     `1005` or `#1005`, the task with this number matches too. A blank text is
                 *     no search. Tasks of every state are found unless `state` or `step_status`
                 *     narrows them.
                 */
                q?: components["parameters"]["Search"];
                /**
                 * @description Only the tasks of this release: `released_in` is the release, or it is
                 *     the `target_release` and the task has no `released_in` or the release
                 *     is not published in its project.
                 */
                release?: components["schemas"]["TargetRelease"];
            };
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The board. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Board"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listDecisions: {
        parameters: {
            query?: {
                /** @description Only the records of this project and the global ones. */
                project_id?: string;
                /**
                 * @description Words to search in the title and the text, without regard to case. `"a phrase"`, `or` and
                 *     `-word` work as in a web search. A blank text is no search.
                 */
                q?: string;
                /** @description Only the global records, or only those that are not global. */
                scope?: components["schemas"]["DecisionScope"];
                /** @description Only records with one of these statuses. */
                status?: components["schemas"]["DecisionStatus"][];
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of records. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "items": [
                     *         {
                     *           "id": "01a2a6d4-3c78-7718-8af7-000000000010",
                     *           "number": 1,
                     *           "title": "Store sessions in PostgreSQL",
                     *           "status": "accepted",
                     *           "scope": "project",
                     *           "date": "2026-03-02",
                     *           "superseded_by": null,
                     *           "retired_to": null,
                     *           "summary": "Sessions must survive a restart.",
                     *           "repository_url": "git@github.com:example-org/shop.git",
                     *           "path": "decisions/0001-store-sessions-in-postgresql.md",
                     *           "url": "https://github.com/example-org/shop/blob/0123456789012345678901234567890123456789/decisions/0001-store-sessions-in-postgresql.md"
                     *         }
                     *       ],
                     *       "next_cursor": null
                     *     }
                     */
                    "application/json": components["schemas"]["DecisionList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getDecision: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                decision_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The record. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01a2a6d4-3c78-7718-8af7-000000000010",
                     *       "number": 1,
                     *       "title": "Store sessions in PostgreSQL",
                     *       "status": "accepted",
                     *       "scope": "project",
                     *       "date": "2026-03-02",
                     *       "superseded_by": null,
                     *       "retired_to": null,
                     *       "summary": "Sessions must survive a restart.",
                     *       "repository_url": "git@github.com:example-org/shop.git",
                     *       "path": "decisions/0001-store-sessions-in-postgresql.md",
                     *       "url": "https://github.com/example-org/shop/blob/0123456789012345678901234567890123456789/decisions/0001-store-sessions-in-postgresql.md",
                     *       "body": "# Store sessions in PostgreSQL\n\n## Context\n\nSessions must survive a restart.\n"
                     *     }
                     */
                    "application/json": components["schemas"]["DecisionDetail"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getProjectConcept: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The concept and the state of the index. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "concept": "# Shop\n\nSells mugs.\n",
                     *       "commit": "0123456789012345678901234567890123456789",
                     *       "indexed_at": "2026-03-02T09:00:00Z",
                     *       "skipped": [
                     *         {
                     *           "path": "decisions/0002-no-front-matter.md",
                     *           "reason": "no_front_matter"
                     *         }
                     *       ]
                     *     }
                     */
                    "application/json": components["schemas"]["ProjectConcept"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listAllReleases: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of releases. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProjectReleaseList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listReleases: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of releases. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRelease: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["TargetRelease"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The release. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseDetail"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    publishRelease: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["Version"];
            };
            cookie?: never;
        };
        /** @description The publication time. It defaults to the current time. */
        requestBody?: {
            content: {
                "application/json": components["schemas"]["PublishRelease"];
            };
        };
        responses: {
            /** @description The release after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseDetail"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    checkRelease: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                project_id: components["parameters"]["ProjectId"];
                release: components["schemas"]["Version"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The release, with the check asked for. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseDetail"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listWorkflows: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of workflows. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkflowList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The workflow name, rules and ordered steps. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["WorkflowWrite"];
            };
        };
        responses: {
            /** @description The workflow. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workflow"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    importWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description A WorkflowWrite document in YAML. */
        requestBody: {
            content: {
                "application/yaml": string;
            };
        };
        responses: {
            /** @description The workflow. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workflow"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The workflow. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workflow"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    replaceWorkflow: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        /** @description The version being edited and the replacement workflow. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["WorkflowReplace"];
            };
        };
        responses: {
            /** @description The workflow. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workflow"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    deleteWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The workflow is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    copyWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        /** @description An optional name for the copy. */
        requestBody?: {
            content: {
                "application/json": components["schemas"]["WorkflowCopy"];
            };
        };
        responses: {
            /** @description The copy. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Workflow"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    compareWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The differences. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkflowComparison"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getWorkflowRevision: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
                number: number;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revision. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WorkflowRevision"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    exportWorkflow: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                workflow_id: components["parameters"]["WorkflowId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The workflow as YAML. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/yaml": string;
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listRunners: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of runners. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createRunner: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The runner name, capacity, hours and access settings. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["RunnerWrite"];
            };
        };
        responses: {
            /** @description The runner and its token. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerWithToken"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunner: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runner. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Runner"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    replaceRunner: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        /** @description The complete runner settings, including capacity and hours. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["RunnerWrite"];
            };
        };
        responses: {
            /** @description The runner. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Runner"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    deleteRunner: {
        parameters: {
            query?: {
                /** @description Delete the runner although commits that were never pushed could be lost. */
                discard_unpushed?: boolean;
            };
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runner is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunnerMetrics: {
        parameters: {
            query?: {
                /**
                 * @description How far back the series goes, and so the bucket: `1h` in 1 minute, `24h` in 10 minutes, `7d` in
                 *     1 hour, `30d` in 4 hours and `365d` in 2 days.
                 */
                range?: "1h" | "24h" | "7d" | "30d" | "365d";
            };
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The series. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerMetricsSeries"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    checkRunnerSignIn: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runner was asked. */
            202: {
                headers: {
                    "Cache-Control"?: "no-store";
                    [name: string]: unknown;
                };
                content?: never;
            };
            409: components["responses"]["Problem"];
            422: components["responses"]["Problem"];
            default: components["responses"]["Problem"];
        };
    };
    startRunnerSignIn: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        /** @description The agent program and account to sign in. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SignInStart"];
            };
        };
        responses: {
            /** @description The sign-in. */
            201: {
                headers: {
                    "Cache-Control"?: "no-store";
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignIn"];
                };
            };
            409: components["responses"]["Problem"];
            422: components["responses"]["Problem"];
            default: components["responses"]["Problem"];
        };
    };
    getRunnerSignIn: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
                sign_in_id: components["parameters"]["SignInId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The sign-in. */
            200: {
                headers: {
                    "Cache-Control"?: "no-store";
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignIn"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    cancelRunnerSignIn: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
                sign_in_id: components["parameters"]["SignInId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The sign-in, canceled. */
            200: {
                headers: {
                    "Cache-Control"?: "no-store";
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignIn"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    rotateRunnerToken: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runner and its new token. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerWithToken"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listHosts: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of hosts. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HostList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createHost: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The name to display for the new host. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["HostCreate"];
            };
        };
        responses: {
            /** @description The host. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Host"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getHost: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The host. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Host"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    replaceHost: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        /** @description The new display name of the host. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["HostUpdate"];
            };
        };
        responses: {
            /** @description The host. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Host"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteHost: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The host is removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    createHostCommand: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        /** @description How long the command is valid. Without a body it is one hour. */
        requestBody?: {
            content: {
                /**
                 * @example {
                 *       "expires_in_seconds": 600
                 *     }
                 */
                "application/json": components["schemas"]["HostCommandCreate"];
            };
        };
        responses: {
            /** @description The command. It is shown this once. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HostCommand"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getHostInstallScript: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The script. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/x-shellscript": string;
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    enrollHost: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The lasting token of the service of the host. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HostEnrollment"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    startHostOperation: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
            };
            cookie?: never;
        };
        /** @description The operation and, for setup, the installation settings. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["HostOperationStart"];
            };
        };
        responses: {
            /** @description The operation, running. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HostOperation"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getHostOperation: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                host_id: components["parameters"]["HostId"];
                operation_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The operation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HostOperation"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRentalOffer: {
        parameters: {
            query: {
                server_type: string;
                location: string;
                hours: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The offer. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "server_type": "cpx62",
                     *       "location": "fsn1",
                     *       "hours": 4,
                     *       "cores": 16,
                     *       "memory_gb": 32,
                     *       "currency": "EUR",
                     *       "server_price_hourly": 0.099,
                     *       "server_price_monthly": 61.5,
                     *       "ipv4_price_hourly": 0.001,
                     *       "ipv4_price_monthly": 0.6,
                     *       "highest_cost": 0.4
                     *     }
                     */
                    "application/json": components["schemas"]["RentalOffer"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listRentals: {
        parameters: {
            query?: {
                /** @description Only the rentals in this state. Without it every rental that did not end. */
                state?: components["schemas"]["RentalState"];
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of rentals. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "items": [
                     *         {
                     *           "id": "01a2d5c0-7a10-7c3e-9b52-4f6a8d1e2c30",
                     *           "name": "burst-1",
                     *           "state": "active",
                     *           "host_id": "01a2d5c0-7a11-7c3e-9b52-4f6a8d1e2c31",
                     *           "runner_id": "01a2d5c3-1f20-7c3e-9b52-4f6a8d1e2c32",
                     *           "server_type": "cpx62",
                     *           "location": "fsn1",
                     *           "hours": 4,
                     *           "slots": [
                     *             {
                     *               "agent_type": "claude",
                     *               "slots": 4,
                     *               "account": "claude-a"
                     *             },
                     *             {
                     *               "agent_type": "codex",
                     *               "slots": 2
                     *             }
                     *           ],
                     *           "priority": -10,
                     *           "created_at": "2027-01-05T09:00:00Z",
                     *           "ends_at": "2027-01-05T13:01:00Z",
                     *           "server_created_at": "2027-01-05T09:01:10Z",
                     *           "ended_at": null,
                     *           "price_hourly": 0.1,
                     *           "currency": "EUR",
                     *           "cost": 0.2,
                     *           "running_tasks": [
                     *             {
                     *               "id": "01a2d5c4-2b30-7c3e-9b52-4f6a8d1e2c33",
                     *               "number": 812,
                     *               "title": "Add a health check"
                     *             }
                     *           ],
                     *           "waiting_for": null,
                     *           "runners_url": "https://windkraft.example.com/runners"
                     *         }
                     *       ],
                     *       "next_cursor": null
                     *     }
                     */
                    "application/json": components["schemas"]["RentalList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createRental: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description What to rent and how the runner takes work. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "name": "burst-1",
                 *       "server_type": "cpx62",
                 *       "location": "fsn1",
                 *       "hours": 4,
                 *       "slots": [
                 *         {
                 *           "agent_type": "claude",
                 *           "slots": 4,
                 *           "account": "claude-a"
                 *         },
                 *         {
                 *           "agent_type": "codex",
                 *           "slots": 2
                 *         }
                 *       ],
                 *       "priority": -10
                 *     }
                 */
                "application/json": components["schemas"]["RentalCreate"];
            };
        };
        responses: {
            /** @description The rental. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01a2d5c0-7a10-7c3e-9b52-4f6a8d1e2c30",
                     *       "name": "burst-1",
                     *       "state": "preparing",
                     *       "host_id": "01a2d5c0-7a11-7c3e-9b52-4f6a8d1e2c31",
                     *       "runner_id": null,
                     *       "server_type": "cpx62",
                     *       "location": "fsn1",
                     *       "hours": 4,
                     *       "slots": [
                     *         {
                     *           "agent_type": "claude",
                     *           "slots": 4,
                     *           "account": "claude-a"
                     *         },
                     *         {
                     *           "agent_type": "codex",
                     *           "slots": 2
                     *         }
                     *       ],
                     *       "priority": -10,
                     *       "created_at": "2027-01-05T09:00:00Z",
                     *       "ends_at": null,
                     *       "server_created_at": null,
                     *       "ended_at": null,
                     *       "price_hourly": 0.1,
                     *       "currency": "EUR",
                     *       "cost": 0,
                     *       "running_tasks": [],
                     *       "waiting_for": null,
                     *       "runners_url": "https://windkraft.example.com/runners"
                     *     }
                     */
                    "application/json": components["schemas"]["Rental"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRental: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The rental. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01a2d5c0-7a10-7c3e-9b52-4f6a8d1e2c30",
                     *       "name": "burst-1",
                     *       "state": "active",
                     *       "host_id": "01a2d5c0-7a11-7c3e-9b52-4f6a8d1e2c31",
                     *       "runner_id": "01a2d5c3-1f20-7c3e-9b52-4f6a8d1e2c32",
                     *       "server_type": "cpx62",
                     *       "location": "fsn1",
                     *       "hours": 4,
                     *       "slots": [
                     *         {
                     *           "agent_type": "claude",
                     *           "slots": 4,
                     *           "account": "claude-a"
                     *         },
                     *         {
                     *           "agent_type": "codex",
                     *           "slots": 2
                     *         }
                     *       ],
                     *       "priority": -10,
                     *       "created_at": "2027-01-05T09:00:00Z",
                     *       "ends_at": "2027-01-05T13:01:00Z",
                     *       "server_created_at": "2027-01-05T09:01:10Z",
                     *       "ended_at": null,
                     *       "price_hourly": 0.1,
                     *       "currency": "EUR",
                     *       "cost": 0.2,
                     *       "running_tasks": [
                     *         {
                     *           "id": "01a2d5c4-2b30-7c3e-9b52-4f6a8d1e2c33",
                     *           "number": 812,
                     *           "title": "Add a health check"
                     *         }
                     *       ],
                     *       "waiting_for": null,
                     *       "runners_url": "https://windkraft.example.com/runners"
                     *     }
                     */
                    "application/json": components["schemas"]["Rental"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    confirmRentalProject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        /** @description The firewall that was created for the rental. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "firewall_id": 1234567
                 *     }
                 */
                "application/json": components["schemas"]["RentalProjectConfirm"];
            };
        };
        responses: {
            /** @description The rental. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01a2d5c0-7a10-7c3e-9b52-4f6a8d1e2c30",
                     *       "name": "burst-1",
                     *       "state": "active",
                     *       "host_id": "01a2d5c0-7a11-7c3e-9b52-4f6a8d1e2c31",
                     *       "runner_id": "01a2d5c3-1f20-7c3e-9b52-4f6a8d1e2c32",
                     *       "server_type": "cpx62",
                     *       "location": "fsn1",
                     *       "hours": 4,
                     *       "slots": [
                     *         {
                     *           "agent_type": "claude",
                     *           "slots": 4,
                     *           "account": "claude-a"
                     *         },
                     *         {
                     *           "agent_type": "codex",
                     *           "slots": 2
                     *         }
                     *       ],
                     *       "priority": -10,
                     *       "created_at": "2027-01-05T09:00:00Z",
                     *       "ends_at": "2027-01-05T13:01:00Z",
                     *       "server_created_at": "2027-01-05T09:01:10Z",
                     *       "ended_at": null,
                     *       "price_hourly": 0.1,
                     *       "currency": "EUR",
                     *       "cost": 0.2,
                     *       "running_tasks": [
                     *         {
                     *           "id": "01a2d5c4-2b30-7c3e-9b52-4f6a8d1e2c33",
                     *           "number": 812,
                     *           "title": "Add a health check"
                     *         }
                     *       ],
                     *       "waiting_for": null,
                     *       "runners_url": "https://windkraft.example.com/runners"
                     *     }
                     */
                    "application/json": components["schemas"]["Rental"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    stopRental: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rental_id: components["parameters"]["RentalId"];
            };
            cookie?: never;
        };
        /** @description Whether the live runs are stopped. Without a body they end by themselves. */
        requestBody?: {
            content: {
                /**
                 * @example {
                 *       "stop_runs": true
                 *     }
                 */
                "application/json": components["schemas"]["RentalStop"];
            };
        };
        responses: {
            /** @description The rental. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "id": "01a2d5c0-7a10-7c3e-9b52-4f6a8d1e2c30",
                     *       "name": "burst-1",
                     *       "state": "ending",
                     *       "host_id": "01a2d5c0-7a11-7c3e-9b52-4f6a8d1e2c31",
                     *       "runner_id": "01a2d5c3-1f20-7c3e-9b52-4f6a8d1e2c32",
                     *       "server_type": "cpx62",
                     *       "location": "fsn1",
                     *       "hours": 4,
                     *       "slots": [
                     *         {
                     *           "agent_type": "claude",
                     *           "slots": 4,
                     *           "account": "claude-a"
                     *         },
                     *         {
                     *           "agent_type": "codex",
                     *           "slots": 2
                     *         }
                     *       ],
                     *       "priority": -10,
                     *       "created_at": "2027-01-05T09:00:00Z",
                     *       "ends_at": "2027-01-05T13:01:00Z",
                     *       "server_created_at": "2027-01-05T09:01:10Z",
                     *       "ended_at": null,
                     *       "price_hourly": 0.1,
                     *       "currency": "EUR",
                     *       "cost": 0.4,
                     *       "running_tasks": [
                     *         {
                     *           "id": "01a2d5c4-2b30-7c3e-9b52-4f6a8d1e2c33",
                     *           "number": 812,
                     *           "title": "Add a health check"
                     *         }
                     *       ],
                     *       "waiting_for": "1 live run on the runner has to end first.",
                     *       "runners_url": "https://windkraft.example.com/runners"
                     *     }
                     */
                    "application/json": components["schemas"]["Rental"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunnerLogin: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The stored login. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerLogin"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteRunnerLogin: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The login is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    updateRunnerLogin: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The GitHub login settings to store or a request to clear them. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["RunnerLoginUpdate"];
            };
        };
        responses: {
            /** @description The stored login. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunnerLogin"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listTasks: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                /**
                 * @description Search words, split at white space. Every word must occur in the title or
                 *     the description, as a part of a word and without regard to case. `%`, `_`
                 *     and `\` are ordinary characters. When the whole text is a number, such as
                 *     `1005` or `#1005`, the task with this number matches too. A blank text is
                 *     no search. Tasks of every state are found unless `state` or `step_status`
                 *     narrows them.
                 */
                q?: components["parameters"]["Search"];
                project_id?: string;
                /** @description One or more states, comma separated. */
                state?: components["schemas"]["TaskState"][];
                /** @description One or more step statuses, comma separated. */
                step_status?: components["schemas"]["StepStatus"][];
                step_key?: components["schemas"]["StepKey"];
                priority?: components["schemas"]["Priority"];
                /**
                 * @description Only the tasks of this release: `released_in` is the release, or it is
                 *     the `target_release` and the task has no `released_in` or the release
                 *     is not published in its project.
                 */
                release?: components["schemas"]["TargetRelease"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of tasks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path?: never;
            cookie?: never;
        };
        /** @description The project, title and initial task settings. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskCreate"];
            };
        };
        responses: {
            /** @description The task. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    listSimilarTasks: {
        parameters: {
            query: {
                title: string;
                /** @description Only tasks of this project. Without it, all projects. */
                project_id?: string;
                /** @description Also the `done` and `canceled` tasks that take repeats. */
                closed?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The similar tasks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SimilarTaskList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    setTargetRelease: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path?: never;
            cookie?: never;
        };
        /** @description The task IDs and the target release to assign. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SetTargetRelease"];
            };
        };
        responses: {
            /** @description The named tasks after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TargetReleaseResult"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    getTask: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    updateTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The task fields to change. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskUpdate"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    getTaskUsage: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The usage. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskUsage"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getTaskRounds: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The rounds. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskRounds"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listTaskOpinions: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The rounds. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpinionRoundList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    requestTaskOpinions: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The models of this round. */
        requestBody?: {
            content: {
                "application/json": components["schemas"]["OpinionRoundRequest"];
            };
        };
        responses: {
            /** @description The round. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpinionRound"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    respondToTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The pending request ID, the chosen outcome and any answers. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["HumanResponse"];
            };
        };
        responses: {
            /** @description The task after the move. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    deferTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    activateTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    passOnTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description What the person needs to decide or do. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskPassOn"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    holdTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The reason for the hold and any task it depends on. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskHoldCreate"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    endTaskHold: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    setTaskLevel: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The notification level for this task. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskLevelSet"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    startTaskAnyway: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    retryTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    moveTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The key of the destination step in the workflow. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskMove"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    rebindTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The runner ID, or null to let the scheduler choose. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["TaskRebind"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    cancelTask: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The reason for canceling the task. */
        requestBody?: {
            content: {
                "application/json": components["schemas"]["TaskCancel"];
            };
        };
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    reopenTask: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    acknowledgeTask: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The task is marked as seen. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    listComments: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of comments. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CommentList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createComment: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                task_id: components["parameters"]["TaskId"];
            };
            cookie?: never;
        };
        /** @description The text of the comment. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CommentCreate"];
            };
        };
        responses: {
            /** @description The comment. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Comment"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    listInbox: {
        parameters: {
            query?: {
                audience?: "person" | "orchestrator" | "all";
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of inbox items. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["InboxList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listInboxDone: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of finished tasks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["InboxDoneList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    acknowledgeAllInboxDone: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All finished tasks are marked as seen. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    closeCaughtSecret: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                secret_id: string;
            };
            cookie?: never;
        };
        /** @description The resolution of the secret alert. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "resolution": "replaced"
                 *     }
                 */
                "application/json": components["schemas"]["CaughtSecretClose"];
            };
        };
        responses: {
            /** @description The item is closed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    listSessions: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                task_id?: string;
                runner_id?: string;
                /** @description Only sessions with a run in state `starting` or `running`. */
                running?: boolean;
                /** @description Only sessions that have this project among their `projects`. An unknown ID gives an empty page. */
                project_id?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of sessions. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SessionList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The session. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Session"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    stopRun: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Run"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    getRunRecording: {
        parameters: {
            query?: {
                offset?: number;
            };
            header?: never;
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Terminal bytes. */
            200: {
                headers: {
                    "X-Recording-Size"?: number;
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    watchRunTerminal: {
        parameters: {
            query?: {
                offset?: number;
            };
            header?: never;
            path: {
                run_id: components["parameters"]["RunId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Switching to the websocket protocol. */
            101: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunActivity: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The size of a bucket. Default is `1h`. */
                bucket?: "5m" | "15m" | "1h" | "6h" | "1d";
                /** @description Split each bucket by this dimension. Default is `runner`. */
                group_by?: components["schemas"]["RunGroupBy"];
                /** @description Only the runs of tasks of this project. Old turns of chats, turns of the orchestrator and old sortings of messages have no project. */
                project?: string;
                /** @description Only the runs of this provider account. */
                account?: string;
                /** @description Only the runs of sessions on this runner. */
                runner?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The live runs over time. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunActivity"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunEndings: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The size of a bucket. Default is `1h`. */
                bucket?: "5m" | "15m" | "1h" | "6h" | "1d";
                /** @description Only the runs of tasks of this project. Old turns of chats, turns of the orchestrator and old sortings of messages have no project. */
                project?: string;
                /** @description Only the runs of this provider account. */
                account?: string;
                /** @description Only the runs of sessions on this runner. */
                runner?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The endings over time, the totals and the newest runs that hit their time limit. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunEndings"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getRunStatistics: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description Split the numbers by this dimension. Default is `step`. */
                group_by?: components["schemas"]["StatisticsGroupBy"];
                /** @description Only the tasks of this project. */
                project?: string;
                /**
                 * @description Only the work of this provider account: for returns and first pass the account of the work run, for
                 *     failed and repeated runs the account of the run.
                 */
                account?: string;
                /** @description Only the work on this runner, applied like `account`. */
                runner?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The statistics. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunStatistics"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listStatisticsTasks: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description Split the numbers by this dimension. Default is `step`. */
                group_by?: components["schemas"]["StatisticsGroupBy"];
                /** @description Only the tasks of this project. */
                project?: string;
                /**
                 * @description Only the work of this provider account: for returns and first pass the account of the work run, for
                 *     failed and repeated runs the account of the run.
                 */
                account?: string;
                /** @description Only the work on this runner, applied like `account`. */
                runner?: string;
                /** @description The number to list. */
                metric: components["schemas"]["StatisticsMetric"];
                /** @description Only the cases of this group of `group_by`. Without it the cases of all groups. */
                key?: string;
                /**
                 * @description Narrows the metric. `returned`: a return reason. `failed`: a failure reason. `repeated`:
                 *     `another_round` or `after_failure`. `rounds`: `first_pass`, the tasks with one round. `finding`:
                 *     `open`, `done`, `rejected` or a rejection reason, where `not_recorded` is a rejection without one.
                 */
                reason?: string;
                /** @description `check_failed` and `check_repeated`: only the check with this name. */
                check?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The tasks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["StatisticsTaskList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getActivityToday: {
        parameters: {
            query?: {
                /**
                 * @description An IANA time zone name such as `Europe/Berlin`. It sets only which day it is and the days of
                 *     opened and closed tasks. An unknown name is a field error. Default is `UTC`.
                 */
                time_zone?: string;
                /** @description Only the tasks of this project. */
                project?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The numbers of today. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ActivityToday"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getTaskActivity: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The size of a bucket. Default is `1h`. */
                bucket?: "5m" | "15m" | "1h" | "6h" | "1d";
                /**
                 * @description An IANA time zone name such as `Europe/Berlin`. It sets only which day it is and the days of
                 *     opened and closed tasks. An unknown name is a field error. Default is `UTC`.
                 */
                time_zone?: string;
                /** @description Only the tasks of this project. */
                project?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Tasks over time. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TaskActivity"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getResourceActivity: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The size of a bucket. Default is `1h`. */
                bucket?: "5m" | "15m" | "1h" | "6h" | "1d";
                /** @description CPU, memory and slots of this runner only. */
                runner?: string;
                /** @description The quota of this provider account only. */
                account?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Resources over time. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResourceActivity"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getLimitActivity: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The limits of this provider account only. */
                account?: string;
                /** @description This limit only: `five_hour`, `week` or `model:<name>` for the limit of one model. */
                window?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The limits over time. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LimitActivity"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getActivityReading: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The findings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ActivityReading"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getOrchestratorActivity: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The report. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "from": "2026-12-01T00:00:00Z",
                     *       "to": "2026-12-08T00:00:00Z",
                     *       "turns": [
                     *         {
                     *           "source": "built_in",
                     *           "stage": "sort",
                     *           "turns": 12,
                     *           "runs": 13,
                     *           "runs_with_usage": 13,
                     *           "input_tokens": 52000,
                     *           "output_tokens": 6100,
                     *           "cache_read_tokens": 310000,
                     *           "cache_creation_tokens": 22000,
                     *           "cost_usd": 0.84
                     *         },
                     *         {
                     *           "source": "built_in",
                     *           "stage": "decide",
                     *           "turns": 7,
                     *           "runs": 7,
                     *           "runs_with_usage": 7,
                     *           "input_tokens": 41000,
                     *           "output_tokens": 9800,
                     *           "cache_read_tokens": 520000,
                     *           "cache_creation_tokens": 31000,
                     *           "cost_usd": 2.1
                     *         },
                     *         {
                     *           "source": "external",
                     *           "stage": "decide",
                     *           "turns": 2,
                     *           "runs": 0,
                     *           "runs_with_usage": 0,
                     *           "input_tokens": null,
                     *           "output_tokens": null,
                     *           "cache_read_tokens": null,
                     *           "cache_creation_tokens": null,
                     *           "cost_usd": null
                     *         }
                     *       ],
                     *       "decisions": [
                     *         {
                     *           "key": "tasks",
                     *           "mode": "alone",
                     *           "alone": 10,
                     *           "accepted": 0,
                     *           "passed_on": 0,
                     *           "declined": 0,
                     *           "taken_back": 2
                     *         }
                     *       ],
                     *       "answers": {
                     *         "total": {
                     *           "count": 3,
                     *           "median_seconds": 540,
                     *           "slowest_tenth_seconds": 3600
                     *         },
                     *         "proposals": {
                     *           "count": 1,
                     *           "median_seconds": 540,
                     *           "slowest_tenth_seconds": 540
                     *         },
                     *         "questions": {
                     *           "count": 1,
                     *           "median_seconds": 120,
                     *           "slowest_tenth_seconds": 120
                     *         },
                     *         "passed_on": {
                     *           "count": 1,
                     *           "median_seconds": 3600,
                     *           "slowest_tenth_seconds": 3600
                     *         }
                     *       }
                     *     }
                     */
                    "application/json": components["schemas"]["OrchestratorActivity"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getSettings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The settings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Settings"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    replaceSettings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The replacement settings for this installation. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SettingsWrite"];
            };
        };
        responses: {
            /** @description The settings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Settings"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getScheduler: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The state. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Scheduler"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    updateScheduler: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description Whether to pause the scheduler. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SchedulerUpdate"];
            };
        };
        responses: {
            /** @description The state. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Scheduler"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listRunBlockers: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The entries, empty when nothing blocks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunBlockerList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getUsage: {
        parameters: {
            query?: {
                /** @description The first day, UTC. Default is 29 days before `to`. */
                from?: string;
                /** @description The last day, UTC, inclusive. Default is today. */
                to?: string;
                /** @description Split each day by this dimension. */
                group_by?: components["schemas"]["UsageGroupBy"];
                /** @description Only the runs of tasks of this project. */
                project?: string;
                /** @description Only the runs of this account. */
                account?: string;
                /**
                 * @description Whose usage counts: `all` (default) the runs and the external sessions, `runs` the runs alone,
                 *     `external` the external sessions alone.
                 */
                sessions?: components["schemas"]["UsageSessions"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The report. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReport"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getUsageSummary: {
        parameters: {
            query: {
                from: string;
                to: string;
                /** @description Only the runs of tasks of this project. */
                project?: string;
                /** @description Only the runs of this account. */
                account?: string;
                /** @description Account and agent type separated by a slash. */
                provider?: string;
                step?: string;
                workflow?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Attributed tokens and observed reading. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageSummary"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listUsageReporters: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The computers. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReporterList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createUsageReporter: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The name of the computer and the account it reports for. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "name": "laptop",
                 *       "account": "claude-a"
                 *     }
                 */
                "application/json": components["schemas"]["UsageReporterCreate"];
            };
        };
        responses: {
            /** @description The computer and its token. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReporterCreated"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    revokeUsageReporter: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                reporter_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The token is revoked. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    reportExternalUsage: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The usage records from sessions outside Windkraft. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ExternalUsageSubmission"];
            };
        };
        responses: {
            /** @description What became of the requests. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ExternalUsageReceipt"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getExternalUsage: {
        parameters: {
            query?: {
                /** @description The first day, UTC. Default is 29 days before `to`. */
                from?: string;
                /** @description The last day, UTC, inclusive. Default is today. */
                to?: string;
                /** @description Only the sessions of this account. */
                account?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The report. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ExternalUsageReport"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listUsageReviews: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The reviews. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReviewList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    requestUsageReview: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The start and end of the period to review. */
        requestBody: {
            content: {
                /** @example {} */
                "application/json": components["schemas"]["UsageReviewRequest"];
            };
        };
        responses: {
            /** @description The review that waits for its run. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReview"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getUsageReview: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                review_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The review. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageReview"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createUsageReviewTask: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                review_id: string;
                /** @description The number of the finding. */
                number: number;
            };
            cookie?: never;
        };
        /** @description The project and task settings for the review finding. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "project_id": "01a2a6d4-3c78-7718-8af7-000000000001"
                 *     }
                 */
                "application/json": components["schemas"]["UsageReviewTaskRequest"];
            };
        };
        responses: {
            /** @description The new task. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Task"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getUsageSeries: {
        parameters: {
            query: {
                from: string;
                /** @description The end of the range, exclusive. */
                to: string;
                /** @description The size of a bucket. Default is `1h`. */
                bucket?: "1m" | "5m" | "15m" | "1h" | "6h" | "1d";
                /** @description Split each bucket by this dimension. */
                group_by?: components["schemas"]["UsageGroupBy"];
                /** @description Only the runs of tasks of this project. */
                project?: string;
                /** @description Only the runs of this account. */
                account?: string;
                /**
                 * @description Whose usage counts: `all` (default) the runs and the external sessions, `runs` the runs alone,
                 *     `external` the external sessions alone.
                 */
                sessions?: components["schemas"]["UsageSessions"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The series. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UsageSeries"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listBudgets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The budgets, sorted by account. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Budget"][];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    replaceBudgets: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path?: never;
            cookie?: never;
        };
        /** @description The complete list of account budgets. Omitted accounts lose their budgets. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetUpdate"][];
            };
        };
        responses: {
            /** @description The budgets, sorted by account. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Budget"][];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    listProviderAccounts: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The accounts, sorted by name, and the models the programs offer. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderAccountList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createProviderAccount: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The provider family, account name and billing settings. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProviderAccountWrite"];
            };
        };
        responses: {
            /** @description The account. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderAccount"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteProviderAccount: {
        parameters: {
            query?: {
                /** @description Take the account off every runner in the same step. */
                detach?: boolean;
            };
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The account is removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    updateProviderAccount: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
            };
            cookie?: never;
        };
        /** @description The account fields to change. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProviderAccountPatch"];
            };
        };
        responses: {
            /** @description The account. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderAccount"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    attachProviderAccount: {
        parameters: {
            query?: {
                /** @description Replace the account that uses the default login of the program. When no account uses it, replace the only account of the program on the runner. */
                replace?: boolean;
            };
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The account on the runner. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProviderAccountRunner"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    detachProviderAccount: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: components["parameters"]["ProviderAccountName"];
                runner_id: components["parameters"]["RunnerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The account is off the runner. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getPushConfig: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The key. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PushConfig"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createPushSubscription: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The browser subscription endpoint, keys and locale. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["PushSubscriptionCreate"];
            };
        };
        responses: {
            /** @description The subscription. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PushSubscription"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deletePushSubscription: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                push_subscription_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    listSources: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of sources. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SourceList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createSource: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The source, destination project and rules for starting tasks. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SourceCreate"];
            };
        };
        responses: {
            /** @description The source. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Source"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getSource: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                source_id: components["parameters"]["SourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The source. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Source"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteSource: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                source_id: components["parameters"]["SourceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The source is deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    updateSource: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                source_id: components["parameters"]["SourceId"];
            };
            cookie?: never;
        };
        /** @description The source settings to change. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SourceUpdate"];
            };
        };
        responses: {
            /** @description The source. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Source"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listIncomingItems: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                state?: components["schemas"]["IncomingState"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of items. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IncomingItemList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    acceptIncomingItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                item_id: components["parameters"]["IncomingItemId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The item, now started. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IncomingItem"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    ignoreIncomingItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                item_id: components["parameters"]["IncomingItemId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The item, now ignored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IncomingItem"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    receiveGitHubHook: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The original GitHub delivery bytes covered by the signature. */
        requestBody: {
            content: {
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /** @description Handled or ignored. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    receiveGitHubChecksHook: {
        parameters: {
            query?: never;
            header: {
                /**
                 * @description The event that triggered the delivery.
                 * @example push
                 */
                "X-GitHub-Event"?: string;
                /** @description The prefix `sha256=` followed by the hexadecimal HMAC-SHA256 of the raw body. */
                "X-Hub-Signature-256": string;
            };
            path?: never;
            cookie?: never;
        };
        /** @description The original bytes of the GitHub delivery. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "repository": {
                 *         "owner": {
                 *           "login": "example"
                 *         },
                 *         "name": "shop"
                 *       }
                 *     }
                 */
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /** @description Accepted or ignored. The response has no body. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Problem"];
            403: components["responses"]["Problem"];
            404: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            429: components["responses"]["Problem"];
            default: components["responses"]["Problem"];
        };
    };
    receiveLinearHook: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The original Linear delivery bytes covered by the signature. */
        requestBody: {
            content: {
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /** @description Handled or ignored. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    watchEvents: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The event stream. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": components["schemas"]["Event"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    connectRunner: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Switching to the websocket protocol. */
            101: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getOrchestrator: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The orchestrator. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Orchestrator"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    updateOrchestrator: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The orchestrator settings to change, including its authority. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "mode": "external",
                 *       "authority": [
                 *         {
                 *           "key": "plan",
                 *           "mode": "ask"
                 *         }
                 *       ]
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorUpdate"];
            };
        };
        responses: {
            /** @description The orchestrator. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Orchestrator"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createOrchestratorToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The token. Its value is shown this once. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "token": "wko_…",
                     *       "orchestrator_token": {
                     *         "created_at": "2026-12-23T10:00:00Z",
                     *         "created_by": "octocat",
                     *         "last_used_at": null
                     *       }
                     *     }
                     */
                    "application/json": components["schemas"]["OrchestratorTokenCreated"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteOrchestratorToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Revoked. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    listOrchestratorLog: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                state?: components["schemas"]["OrchestratorEntryState"];
                key?: components["schemas"]["OrchestratorKey"];
                task_id?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of entries. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorLogList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    acceptOrchestratorProposal: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The entry. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorLogEntry"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    declineOrchestratorProposal: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        /** @description A comment explaining the decision. */
        requestBody?: {
            content: {
                /**
                 * @example {
                 *       "comment": "Not before the release."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorDecline"];
            };
        };
        responses: {
            /** @description The entry. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorLogEntry"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    takeBackOrchestratorAction: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                entry_id: components["parameters"]["OrchestratorEntryId"];
            };
            cookie?: never;
        };
        /** @description The comment and confirmation for taking back the action. */
        requestBody?: {
            content: {
                /**
                 * @example {
                 *       "comment": "The plan misses the German texts."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorTakeBackRequest"];
            };
        };
        responses: {
            /** @description The entry. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorLogEntry"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listOrchestratorMessages: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
                /**
                 * @description Search words, split at white space. Every word must occur in the title or
                 *     the description, as a part of a word and without regard to case. `%`, `_`
                 *     and `\` are ordinary characters. When the whole text is a number, such as
                 *     `1005` or `#1005`, the task with this number matches too. A blank text is
                 *     no search. Tasks of every state are found unless `state` or `step_status`
                 *     narrows them.
                 */
                q?: components["parameters"]["Search"];
                /** @description Only messages written at or after this time. */
                from?: string;
                /** @description Only messages written before this time. */
                to?: string;
                /** @description The IANA name of the time zone the days are counted in. Default: UTC. */
                time_zone?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of messages. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorMessageList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    postOrchestratorMessage: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The message and, for a correction, the ID of the earlier message. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "body": "The login page shows a typo."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorMessageCreate"];
            };
        };
        responses: {
            /** @description The message. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorMessage"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    getOrchestratorMessage: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                message_id: components["parameters"]["MessageId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The message. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorMessage"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    answerOrchestratorQuestion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                question_id: string;
            };
            cookie?: never;
        };
        /** @description The selected option or a written answer. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "option": 0
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorQuestionAnswer"];
            };
        };
        responses: {
            /** @description The question. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorQuestion"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listOrchestratorTurns: {
        parameters: {
            query?: {
                /** @description Page size. */
                limit?: components["parameters"]["Limit"];
                /** @description The `next_cursor` of the page before. */
                cursor?: components["parameters"]["Cursor"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of turns. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorTurnList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    takeOrchestratorTurn: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path?: never;
            cookie?: never;
        };
        /** @description The wait ID, omitted for the first question. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "wait_id": "01a2a6d4-3c78-7718-8af7-000000000001"
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorTakeTurn"];
            };
        };
        responses: {
            /** @description The wait and its turn, or no turn when nothing is due. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorDelivery"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    retryOrchestratorTurn: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The failed turn. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorTurn"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    writeOrchestratorMessage: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        /** @description The message, questions and cards for the conversation. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "body": "I filed a task for the typo."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorTurnMessage"];
            };
        };
        responses: {
            /** @description The message. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorMessage"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    saveOrchestratorNotes: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        /** @description The notes and lists of open and closed items. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "text": "The typo has a task.",
                 *       "open": [],
                 *       "closed": []
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorNotes"];
            };
        };
        responses: {
            /** @description The turn. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorTurn"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    setOrchestratorTime: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path: {
                turn_id: string;
            };
            cookie?: never;
        };
        /** @description The requested time and a note for the orchestrator. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "at": "2026-12-24T12:00:00Z",
                 *       "note": "Look at the release."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorTimeSet"];
            };
        };
        responses: {
            /** @description The time. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorTimeCreated"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    dropOrchestratorTime: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path: {
                turn_id: string;
                time_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Dropped. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    closeOrchestratorQuestion: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
            };
            path: {
                turn_id: string;
                question_id: string;
            };
            cookie?: never;
        };
        /** @description The reason for closing the question. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "reason": "The task was canceled."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorQuestionClose"];
            };
        };
        responses: {
            /** @description Closed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    getOrchestratorBrief: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The brief. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorBrief"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    listOrchestratorRules: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The rules. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorRuleList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    createOrchestratorRule: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path?: never;
            cookie?: never;
        };
        /** @description The rule text, its project scope and whether it is enabled. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "text": "Ask before you cancel a task."
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorRuleCreate"];
            };
        };
        responses: {
            /** @description The rule. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorRule"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
    importOrchestratorRules: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The list of rules to import. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "rules": [
                 *         {
                 *           "text": "Ask before you cancel a task."
                 *         },
                 *         {
                 *           "text": "Never stop a run at night."
                 *         }
                 *       ]
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorRuleImport"];
            };
        };
        responses: {
            /** @description The rules it added, in the order of the request. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorRuleList"];
                };
            };
            default: components["responses"]["Problem"];
        };
    };
    deleteOrchestratorRule: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                rule_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            default: components["responses"]["Problem"];
        };
    };
    updateOrchestratorRule: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description Why the orchestrator does this, 1 to 1000 characters of UTF-8. Required with the token of the
                 *     orchestrator, where a missing or longer value is answered with 422. Ignored otherwise.
                 * @example The plan covers every point of the task.
                 */
                "Windkraft-Log-Reason"?: components["parameters"]["OrchestratorReason"];
                /**
                 * @description The message of a person this write answers, so that it shows under that message. It was
                 *     delivered to a session outside, in this turn or an earlier one. With the token of the
                 *     orchestrator another value is answered with 400 and nothing is performed. Ignored otherwise.
                 * @example 01a2a6d4-3c78-7718-8af7-000000000002
                 */
                "Windkraft-Message"?: components["parameters"]["OrchestratorAnsweredMessage"];
            };
            path: {
                rule_id: string;
            };
            cookie?: never;
        };
        /** @description The changes to the text, scope or status of the rule. */
        requestBody: {
            content: {
                /**
                 * @example {
                 *       "enabled": false
                 *     }
                 */
                "application/json": components["schemas"]["OrchestratorRuleUpdate"];
            };
        };
        responses: {
            /** @description The rule. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OrchestratorRule"];
                };
            };
            202: components["responses"]["OrchestratorProposed"];
            default: components["responses"]["Problem"];
        };
    };
}
