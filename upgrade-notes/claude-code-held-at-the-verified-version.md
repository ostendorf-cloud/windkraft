### Claude Code stays at the version windkraft was verified with

**Do:** Update each runner host that windkraft set up. On a runner you installed by hand, move Claude Code yourself to the version in the runner configuration reference.
**Where:** Runners page, Update on the host. On a hand installed runner, the shell of the runner user.
**Otherwise:** An `apt upgrade` can still move the package on a host, and a runner installed by hand no longer updates Claude Code in a session. Both show a version warning on the Runners page.
