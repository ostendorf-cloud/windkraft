### The CI and merge checks wait for the required status checks

**Do:** Nothing, unless a runner uses a fine-grained token and a repository requires a check of another app without pinning it to that app. Then pin the check to its app in the rule, or give `gh` a classic token.
**Where:** The rule of the base branch on GitHub, or the login of `gh` on the runner host
**Otherwise:** The runner cannot see that check, and the CI and merge checks end in `timeout`.
