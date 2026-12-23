### A runner reports the Codex sign-in by the key that a run uses

**Do:** On a host with a stored Codex API key, check that its Codex account bills by API. On a host that relies on `OPENAI_API_KEY` alone, set `CODEX_API_KEY` or run `codex login --with-api-key` as the user of the runner.
**Where:** The page Providers, and the environment of the runner.
**Otherwise:** A host with a stored API key shows "Signed in with an API key" and gets no runs of a subscription account. A host with only `OPENAI_API_KEY` shows "Not signed in". A host with a ChatGPT login and `OPENAI_API_KEY` now counts as a subscription.
