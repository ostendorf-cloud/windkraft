### A source and its incoming items belong to one person

**Do:** With Linear sources, set `WINDKRAFT_LINEAR_USERS` to the Linear email of each GitHub login before the upgrade. Everyone except the person who signed in first adds their own sources again. A source added again picks up open issues changed in the last 7 days, also those that the first person has started already.
**Where:** The setting `WINDKRAFT_LINEAR_USERS`, in the Helm chart `api.linearUsers`. Settings, tab Connections, card Sources.
**Otherwise:** The first reconcile run switches the Linear sources off, and other people no longer see the existing sources.
