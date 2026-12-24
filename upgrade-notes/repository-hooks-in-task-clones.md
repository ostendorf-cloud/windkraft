### Runners run the git hooks in `hooks/git` for commits of agents

**Do:** On each runner, install the programs that the hooks in `hooks/git` of your repositories need, for example `python3` for a hook written in Python.
**Where:** The host of each runner
**Otherwise:** A hook that cannot start its program refuses the commit of the agent.
