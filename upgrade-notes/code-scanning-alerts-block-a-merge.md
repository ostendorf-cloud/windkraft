### The merge check names the open code scanning alerts that block a merge

**Do:** When a ruleset of a base branch has a code scanning rule and `gh` on a runner host uses a fine-grained token, give the token Code scanning alerts: read. Otherwise nothing.
**Where:** The token of `gh` on the runner host
**Otherwise:** The merge check cannot name the alerts, and the task needs attention.
