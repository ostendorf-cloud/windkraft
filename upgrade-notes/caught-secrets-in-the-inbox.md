### A caught secret stays in "Needs you" until you close it

**Do:** Check the comments and notifications about secrets caught before the upgrade and replace those logins: they get no item. Update the command line tool `windkraft`. Change scripts that read `GET /inbox` so that they accept items of the kind `secret`, whose `task` and `project_name` can be `null`.
**Where:** The inbox and the comments of the tasks, the hosts that run `windkraft`, your scripts.
**Otherwise:** An earlier login that nobody replaced stays valid. An older command line tool shows a caught secret without a task as an empty row `#0`.
