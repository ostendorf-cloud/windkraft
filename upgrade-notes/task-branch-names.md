### Temporary task branches stop before a push or a first pull request

**Do:** Let running pushes and pull request creation finish before upgrading. Update every runner to 0.18.0 before it takes work again. Inspect any held branch and preserve its commits before resolving the task manually.
**Where:** Open Tasks and compare the branch on the remote with the commit on the runner.
**Otherwise:** An already authorized operation can finish on a temporary branch. Tasks with pushed or unresolved temporary branches need attention before further work.
