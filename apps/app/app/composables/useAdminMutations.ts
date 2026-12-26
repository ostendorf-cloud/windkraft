// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'
import type { Performed } from '~/utils/performed'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): Performed<T> {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data as Performed<T>
}

/** The changes of projects, workflows, runners, settings and the scheduler. */
export function useAdminMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()

  function refresh(...roots: string[]) {
    for (const root of roots) void cache.invalidateQueries({ key: [root] })
  }

  const createProject = useMutation({
    mutation: async (input: Schemas['ProjectCreate']) => body(await $api.POST('/projects', { body: input })),
    onSettled: () => refresh('projects', 'board'),
  })

  const updateProject = useMutation({
    mutation: async (input: { id: string; changes: Schemas['ProjectUpdate'] }) =>
      body(
        await $api.PATCH('/projects/{project_id}', {
          params: { path: { project_id: input.id } },
          body: input.changes,
        }),
      ),
    onSettled: () => refresh('projects', 'board', 'tasks'),
  })

  const liftMergeHold = useMutation({
    mutation: async (id: string) =>
      body(
        await $api.POST('/projects/{project_id}/lift-merge-hold', { params: { path: { project_id: id } } }),
      ),
    onSettled: () => refresh('projects', 'tasks', 'task'),
  })

  // The group of a project is part of the place of its tasks, so the lists of tasks reload too.
  const groupsChanged = () => refresh('projects', 'board', 'tasks', 'task', 'inbox')

  const createPriorityGroup = useMutation({
    mutation: async (name: string) => body(await $api.POST('/priority-groups', { body: { name } })),
    onSettled: groupsChanged,
  })

  const updatePriorityGroup = useMutation({
    mutation: async (input: { id: string; changes: Schemas['PriorityGroupUpdate'] }) =>
      body(
        await $api.PATCH('/priority-groups/{priority_group_id}', {
          params: { path: { priority_group_id: input.id } },
          body: input.changes,
        }),
      ),
    onSettled: groupsChanged,
  })

  const deletePriorityGroup = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/priority-groups/{priority_group_id}', {
        params: { path: { priority_group_id: id } },
      })
    },
    onSettled: groupsChanged,
  })

  const setProjectPriorityGroup = useMutation({
    mutation: async (input: { id: string; group: string | null }) =>
      body(
        await $api.PUT('/projects/{project_id}/priority-group', {
          params: { path: { project_id: input.id } },
          body: { priority_group_id: input.group },
        }),
      ),
    onSettled: groupsChanged,
  })

  const replaceWorkflow = useMutation({
    mutation: async (input: { id: string; workflow: Schemas['WorkflowReplace'] }) =>
      body(
        await $api.PUT('/workflows/{workflow_id}', {
          params: { path: { workflow_id: input.id } },
          body: input.workflow,
        }),
      ),
    // A task that has not started reads the newest revision, so the tasks, an open task and the board reload too.
    onSettled: () => refresh('workflows', 'tasks', 'task', 'board'),
  })

  const copyWorkflow = useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/workflows/{workflow_id}/copy', { params: { path: { workflow_id: id } } })),
    onSettled: () => refresh('workflows'),
  })

  const deleteWorkflow = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/workflows/{workflow_id}', { params: { path: { workflow_id: id } } })
    },
    onSettled: () => refresh('workflows'),
  })

  const replaceRunner = useMutation({
    mutation: async (input: { id: string; runner: Schemas['RunnerWrite'] }) =>
      body(
        await $api.PUT('/runners/{runner_id}', {
          params: { path: { runner_id: input.id } },
          body: input.runner,
        }),
      ),
    onSettled: () => refresh('runners', 'provider-accounts'),
  })

  const deleteRunner = useMutation({
    mutation: async (input: { id: string; discardUnpushed: boolean }) => {
      await $api.DELETE('/runners/{runner_id}', {
        params: { path: { runner_id: input.id }, query: { discard_unpushed: input.discardUnpushed } },
      })
    },
    // The runner leaves accounts and projects, and its tasks lose it.
    onSettled: () =>
      refresh('runners', 'provider-accounts', 'projects', 'tasks', 'task', 'board', 'sessions', 'scheduler'),
  })

  const createHost = useMutation({
    mutation: async (input: Schemas['HostCreate']) => body(await $api.POST('/hosts', { body: input })),
    onSettled: () => refresh('hosts'),
  })

  const replaceHost = useMutation({
    mutation: async (input: { id: string; host: Schemas['HostUpdate'] }) =>
      body(await $api.PUT('/hosts/{host_id}', { params: { path: { host_id: input.id } }, body: input.host })),
    onSettled: () => refresh('hosts'),
  })

  const createHostCommand = useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/hosts/{host_id}/command', { params: { path: { host_id: id } } })),
    onSettled: () => refresh('hosts'),
  })

  const deleteHost = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/hosts/{host_id}', { params: { path: { host_id: id } } })
    },
    onSettled: () => refresh('hosts'),
  })

  const startHostOperation = useMutation({
    mutation: async (input: { id: string; kind: Schemas['HostOperationKind'] }) =>
      body(
        await $api.POST('/hosts/{host_id}/operations', {
          params: { path: { host_id: input.id } },
          body: { kind: input.kind },
        }),
      ),
    onSettled: () => refresh('hosts'),
  })

  // The form of a setup holds logins. Like a token, it must live nowhere but in its dialog, so this is
  // a plain call of the client and not a mutation of the query library, which keeps its variables.
  async function startHostSetup(id: string, setup: Schemas['HostSetup']): Promise<Schemas['HostOperation']> {
    const result = body(
      await $api.POST('/hosts/{host_id}/operations', {
        params: { path: { host_id: id } },
        body: { kind: 'setup', setup },
      }),
    )
    await cache.invalidateQueries({ key: ['hosts'] })
    return result
  }

  // The form of the stored login holds a token and a key: a plain call too, for the same reason.
  async function updateRunnerLogin(input: Schemas['RunnerLoginUpdate']): Promise<Schemas['RunnerLogin']> {
    const result = body(await $api.PATCH('/runner-login', { body: input }))
    await Promise.all([
      cache.invalidateQueries({ key: ['runner-login'] }),
      cache.invalidateQueries({ key: ['hosts'] }),
    ])
    return result
  }

  const deleteRunnerLogin = useMutation({
    mutation: async () => {
      await $api.DELETE('/runner-login')
    },
    onSettled: () => refresh('runner-login', 'hosts'),
  })

  // The token of a runner is shown once. These two calls are plain calls of the client, outside the
  // query library: the library keeps the result of a mutation, and the token must live nowhere else
  // than in the dialog that shows it. The list of runners is read again by hand.
  async function createRunner(input: Schemas['RunnerWrite']): Promise<Schemas['RunnerWithToken']> {
    const result = body(await $api.POST('/runners', { body: input }))
    await cache.invalidateQueries({ key: ['runners'] })
    return result
  }

  async function rotateToken(id: string): Promise<Schemas['RunnerWithToken']> {
    const result = body(
      await $api.POST('/runners/{runner_id}/rotate-token', { params: { path: { runner_id: id } } }),
    )
    await cache.invalidateQueries({ key: ['runners'] })
    return result
  }

  // The link and the code of a sign-in live in the dialog and in the query of the sign-in only, so
  // these calls do not go through the mutation helper of the query library, which would keep the result.
  async function startSignIn(
    runnerId: string,
    agentType: Schemas['AgentType'],
    account?: string | null,
  ): Promise<Schemas['SignIn']> {
    const result = body(
      await $api.POST('/runners/{runner_id}/sign-ins', {
        params: { path: { runner_id: runnerId } },
        body: { agent_type: agentType, ...(account ? { account } : {}) },
      }),
    )
    await cache.invalidateQueries({ key: ['runners'] })
    return result
  }

  async function cancelSignIn(runnerId: string, signInId: string): Promise<Schemas['SignIn']> {
    const result = body(
      await $api.DELETE('/runners/{runner_id}/sign-ins/{sign_in_id}', {
        params: { path: { runner_id: runnerId, sign_in_id: signInId } },
      }),
    )
    await cache.invalidateQueries({ key: ['runners'] })
    return result
  }

  /** Asks the runner to read its sign-in state again. The answer arrives with a runner event. */
  async function checkSignIn(runnerId: string): Promise<void> {
    await $api.POST('/runners/{runner_id}/sign-in-check', { params: { path: { runner_id: runnerId } } })
  }

  // Like the token of a runner, a new API token does not go through the mutation helper of the
  // query library, which would keep the result. The list is read again by hand.
  async function createApiToken(input: Schemas['ApiTokenCreate']): Promise<Schemas['ApiTokenCreated']> {
    const result = body(await $api.POST('/me/tokens', { body: input }))
    await cache.invalidateQueries({ key: ['api-tokens'] })
    return result
  }

  const deleteApiToken = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/me/tokens/{token_id}', { params: { path: { token_id: id } } })
    },
    onSettled: () => refresh('api-tokens'),
  })

  // Like an API token, the new token of a computer does not stay with the query library.
  async function createUsageReporter(
    input: Schemas['UsageReporterCreate'],
  ): Promise<Schemas['UsageReporterCreated']> {
    const result = body(await $api.POST('/usage/reporters', { body: input }))
    await cache.invalidateQueries({ key: ['usage-reporters'] })
    return result
  }

  const revokeUsageReporter = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/usage/reporters/{reporter_id}', { params: { path: { reporter_id: id } } })
    },
    onSettled: () => refresh('usage-reporters'),
  })

  const createSource = useMutation({
    mutation: async (input: Schemas['SourceCreate']) => body(await $api.POST('/sources', { body: input })),
    onSettled: () => refresh('sources'),
  })

  const updateSource = useMutation({
    mutation: async (input: { id: string; changes: Schemas['SourceUpdate'] }) =>
      body(
        await $api.PATCH('/sources/{source_id}', {
          params: { path: { source_id: input.id } },
          body: input.changes,
        }),
      ),
    onSettled: () => refresh('sources'),
  })

  const deleteSource = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/sources/{source_id}', { params: { path: { source_id: id } } })
    },
    onSettled: () => refresh('sources'),
  })

  /** Starts the task of a waiting item. The task shows up in the task lists and on the board. */
  const acceptIncoming = useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/incoming/{item_id}/accept', { params: { path: { item_id: id } } })),
    onSettled: () => refresh('incoming', 'tasks', 'board', 'inbox'),
  })

  const ignoreIncoming = useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/incoming/{item_id}/ignore', { params: { path: { item_id: id } } })),
    onSettled: () => refresh('incoming'),
  })

  const stopRun = useMutation({
    mutation: async (runId: string) =>
      body(await $api.POST('/runs/{run_id}/stop', { params: { path: { run_id: runId } } })),
    onSettled: () => refresh('sessions', 'session', 'tasks', 'task', 'inbox'),
  })

  const requestUsageReview = useMutation({
    mutation: async (input: Schemas['UsageReviewRequest']) =>
      body(await $api.POST('/usage/reviews', { body: input })),
    onSettled: () => refresh('usage-reviews'),
  })

  const createUsageReviewTask = useMutation({
    mutation: async (input: { review: string; number: number; task: Schemas['UsageReviewTaskRequest'] }) =>
      body(
        await $api.POST('/usage/reviews/{review_id}/findings/{number}/task', {
          params: { path: { review_id: input.review, number: input.number } },
          body: input.task,
        }),
      ),
    onSettled: () => refresh('usage-reviews', 'tasks', 'task', 'board', 'projects', 'inbox'),
  })

  const replaceSettings = useMutation({
    mutation: async (input: Schemas['SettingsWrite']) => body(await $api.PUT('/settings', { body: input })),
    // The setting of the global decisions changes the scope of records.
    onSettled: () => refresh('settings', 'decisions'),
  })

  const updateScheduler = useMutation({
    mutation: async (paused: boolean) => body(await $api.PATCH('/scheduler', { body: { paused } })),
    onSettled: () => refresh('scheduler'),
  })

  const replaceBudgets = useMutation({
    mutation: async (budgets: Schemas['BudgetUpdate'][]) =>
      body(await $api.PUT('/budgets', { body: budgets })),
    // A budget changes what the scheduler shows and what blocks an account.
    onSettled: () => refresh('budgets', 'scheduler', 'provider-accounts', 'run-blockers'),
  })

  // An account changes what the scheduler can start and what a runner shows.
  const refreshAccounts = () => refresh('provider-accounts', 'scheduler', 'runners')

  const createProviderAccount = useMutation({
    mutation: async (input: Schemas['ProviderAccountWrite']) =>
      body(await $api.POST('/provider-accounts', { body: input })),
    onSettled: refreshAccounts,
  })

  const updateProviderAccount = useMutation({
    mutation: async (input: { name: string; changes: Schemas['ProviderAccountPatch'] }) =>
      body(
        await $api.PATCH('/provider-accounts/{name}', {
          params: { path: { name: input.name } },
          body: input.changes,
        }),
      ),
    onSettled: (_data, _error, input) => {
      refreshAccounts()
      // A rename changes the name everywhere it is shown.
      if (input.changes.name)
        refresh(
          'runs',
          'task',
          'sessions',
          'workflows',
          'settings',
          'budgets',
          'usage',
          'usage-reporters',
          'activity',
        )
    },
  })

  const deleteProviderAccount = useMutation({
    mutation: async (name: string) => {
      // The server takes the account off its runners and removes it in one step, or changes nothing.
      await $api.DELETE('/provider-accounts/{name}', {
        params: { path: { name }, query: { detach: true } },
      })
    },
    onSettled: refreshAccounts,
  })

  const attachProviderAccount = useMutation({
    mutation: async (input: { name: string; runnerId: string; replace?: boolean }) =>
      body(
        await $api.PUT('/provider-accounts/{name}/runners/{runner_id}', {
          params: {
            path: { name: input.name, runner_id: input.runnerId },
            query: { replace: input.replace ?? false },
          },
        }),
      ),
    onSettled: refreshAccounts,
  })

  const detachProviderAccount = useMutation({
    mutation: async (input: { name: string; runnerId: string }) => {
      await $api.DELETE('/provider-accounts/{name}/runners/{runner_id}', {
        params: { path: { name: input.name, runner_id: input.runnerId } },
      })
    },
    onSettled: refreshAccounts,
  })

  return {
    createProject,
    updateProject,
    liftMergeHold,
    createPriorityGroup,
    updatePriorityGroup,
    deletePriorityGroup,
    setProjectPriorityGroup,
    createRunner,
    replaceRunner,
    deleteRunner,
    rotateToken,
    startSignIn,
    cancelSignIn,
    checkSignIn,
    createHost,
    replaceHost,
    deleteHost,
    createHostCommand,
    startHostOperation,
    startHostSetup,
    updateRunnerLogin,
    deleteRunnerLogin,
    createApiToken,
    deleteApiToken,
    createUsageReporter,
    revokeUsageReporter,
    createSource,
    updateSource,
    deleteSource,
    acceptIncoming,
    ignoreIncoming,
    requestUsageReview,
    createUsageReviewTask,
    replaceSettings,
    replaceWorkflow,
    copyWorkflow,
    deleteWorkflow,
    stopRun,
    updateScheduler,
    replaceBudgets,
    createProviderAccount,
    updateProviderAccount,
    deleteProviderAccount,
    attachProviderAccount,
    detachProviderAccount,
  }
}
